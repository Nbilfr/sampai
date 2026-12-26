package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nbilfr/sampai/internal/auth"
	"github.com/Nbilfr/sampai/internal/ids"
)

type User struct {
	ID    string  `json:"id"`
	Email *string `json:"email"`
	Name  string  `json:"name"`
}

const sessionLife = 30 * 24 * time.Hour

// CreateUser makes an account with its own team and first app.
func (s *Store) CreateUser(ctx context.Context, email, name, passwordHash, teamName string) (User, error) {
	u := User{ID: ids.New("usr"), Email: &email, Name: name}
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into users (id, email, name, password_hash) values ($1, $2, $3, $4)`, u.ID, email, name, passwordHash); err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		_, err := createTeam(ctx, tx, u.ID, teamName, nil)
		return err
	})
	return u, err
}

// CreateGuest makes a user without email whose team disappears after life.
func (s *Store) CreateGuest(ctx context.Context, life time.Duration, maxTeams int) (User, string, error) {
	u := User{ID: ids.New("usr"), Name: "Tamu"}
	var app string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		n, err := scalar[int](ctx, tx, `select count(*) from teams where expires_at > now()`)
		if err != nil {
			return err
		}
		if n >= maxTeams {
			return ErrLimit
		}
		if _, err := tx.Exec(ctx, `insert into users (id, name) values ($1, $2)`, u.ID, u.Name); err != nil {
			return err
		}
		until := time.Now().Add(life)
		team, err := createTeam(ctx, tx, u.ID, "Tim tamu", &until)
		if err != nil {
			return err
		}
		app = ids.New("app")
		_, err = tx.Exec(ctx, `insert into apps (id, team_id, name, schedule) values ($1, $2, 'Toko contoh', 'cepat')`, app, team)
		return err
	})
	return u, app, err
}

func createTeam(ctx context.Context, tx pgx.Tx, owner, name string, expires *time.Time) (string, error) {
	id := ids.New("tim")
	if _, err := tx.Exec(ctx, `insert into teams (id, name, expires_at) values ($1, $2, $3)`, id, name, expires); err != nil {
		return "", err
	}
	_, err := tx.Exec(ctx, `insert into members (team_id, user_id, role) values ($1, $2, $3)`, id, owner, auth.Owner)
	return id, err
}

func (s *Store) CreateTeam(ctx context.Context, owner, name string) (string, error) {
	var id string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		n, err := scalar[int](ctx, tx, `select count(*) from members where user_id = $1 and role = 'pemilik'`, owner)
		if err != nil {
			return err
		}
		if n >= 10 {
			return ErrLimit
		}
		id, err = createTeam(ctx, tx, owner, name, nil)
		return err
	})
	return id, err
}

func (s *Store) PasswordHash(ctx context.Context, email string) (User, string, error) {
	var u User
	var hash string
	err := s.Pool.QueryRow(ctx, `select id, email, name, password_hash from users where email = $1`, email).Scan(&u.ID, &u.Email, &u.Name, &hash)
	if err == pgx.ErrNoRows {
		return u, "", nil
	}
	return u, hash, err
}

func (s *Store) CreateSession(ctx context.Context, user string) (string, time.Time, error) {
	token, until := ids.Token("ses"), time.Now().Add(sessionLife)
	_, err := s.Pool.Exec(ctx, `insert into sessions (token_hash, user_id, expires_at) values ($1, $2, $3)`, auth.HashToken(token), user, until)
	return token, until, err
}

func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	return one[User](ctx, s.Pool, `
		select u.id, u.email, u.name from sessions s join users u on u.id = s.user_id
		where s.token_hash = $1 and s.expires_at > now()`, auth.HashToken(token))
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.Pool.Exec(ctx, `delete from sessions where token_hash = $1`, auth.HashToken(token))
	return err
}

type App struct {
	ID       string `json:"id"`
	TeamID   string `json:"team"`
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
}

type Team struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Role      auth.Role  `json:"role"`
	ExpiresAt *time.Time `json:"expires_at"`
	Apps      []App      `json:"apps" db:"-"`
}

func (s *Store) Teams(ctx context.Context, user string) ([]Team, error) {
	teams, err := many[Team](ctx, s.Pool, `
		select t.id, t.name, m.role, t.expires_at from members m join teams t on t.id = m.team_id
		where m.user_id = $1 and (t.expires_at is null or t.expires_at > now()) order by m.joined_at, t.id`, user)
	if err != nil {
		return nil, err
	}
	apps, err := many[App](ctx, s.Pool, `
		select a.id, a.team_id, a.name, a.schedule from apps a join members m on m.team_id = a.team_id
		where m.user_id = $1 order by a.id`, user)
	if err != nil {
		return nil, err
	}
	for i := range teams {
		teams[i].Apps = []App{}
		for _, a := range apps {
			if a.TeamID == teams[i].ID {
				teams[i].Apps = append(teams[i].Apps, a)
			}
		}
	}
	return teams, nil
}

// Access is what a user may do in a team.
type Access struct {
	TeamID string
	Role   auth.Role
	Guest  bool
}

func (s *Store) TeamAccess(ctx context.Context, user, team string) (Access, error) {
	return one[Access](ctx, s.Pool, `
		select t.id as team_id, m.role, t.expires_at is not null as guest from members m join teams t on t.id = m.team_id
		where m.user_id = $1 and t.id = $2 and (t.expires_at is null or t.expires_at > now())`, user, team)
}

func (s *Store) AppAccess(ctx context.Context, user, app string) (Access, error) {
	return one[Access](ctx, s.Pool, `
		select t.id as team_id, m.role, t.expires_at is not null as guest
		from apps a join teams t on t.id = a.team_id join members m on m.team_id = t.id
		where m.user_id = $1 and a.id = $2 and (t.expires_at is null or t.expires_at > now())`, user, app)
}

func (s *Store) DeleteTeam(ctx context.Context, team string) error {
	return changed(ctx, s.Pool, `delete from teams where id = $1`, team)
}

type Member struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Email    *string   `json:"email"`
	Role     auth.Role `json:"role"`
	JoinedAt time.Time `json:"joined_at"`
}

func (s *Store) Members(ctx context.Context, team string) ([]Member, error) {
	return many[Member](ctx, s.Pool, `
		select u.id, u.name, u.email, m.role, m.joined_at from members m join users u on u.id = m.user_id
		where m.team_id = $1 order by m.joined_at, u.id`, team)
}

// ownersLeft locks the team so two owners cannot both step down at once.
func ownersLeft(ctx context.Context, tx pgx.Tx, team string) error {
	n, err := scalar[int](ctx, tx, `select count(*) from members where team_id = $1 and role = 'pemilik'`, team)
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}

func (s *Store) memberTx(ctx context.Context, team string, fn func(pgx.Tx) error) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := scalar[string](ctx, tx, `select id from teams where id = $1 for no key update`, team); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		return ownersLeft(ctx, tx, team)
	})
}

func (s *Store) SetRole(ctx context.Context, team, user string, role auth.Role) error {
	return s.memberTx(ctx, team, func(tx pgx.Tx) error {
		return changed(ctx, tx, `update members set role = $3 where team_id = $1 and user_id = $2`, team, user, role)
	})
}

func (s *Store) RemoveMember(ctx context.Context, team, user string) error {
	return s.memberTx(ctx, team, func(tx pgx.Tx) error {
		return changed(ctx, tx, `delete from members where team_id = $1 and user_id = $2`, team, user)
	})
}

func (s *Store) MemberRole(ctx context.Context, team, user string) (auth.Role, error) {
	return scalar[auth.Role](ctx, s.Pool, `select role from members where team_id = $1 and user_id = $2`, team, user)
}

type Invite struct {
	ID        string    `json:"id"`
	Role      auth.Role `json:"role"`
	ExpiresAt time.Time `json:"expires_at"`
	Team      string    `json:"team"`
	TeamID    string    `json:"-"`
}

const inviteLife = 7 * 24 * time.Hour

func (s *Store) CreateInvite(ctx context.Context, team, user string, role auth.Role) (string, error) {
	token := ids.Token("und")
	_, err := s.Pool.Exec(ctx, `insert into invites (id, token_hash, team_id, role, created_by, expires_at) values ($1, $2, $3, $4, $5, $6)`,
		ids.New("inv"), auth.HashToken(token), team, role, user, time.Now().Add(inviteLife))
	return token, err
}

const inviteColumns = `select i.id, i.role, i.expires_at, t.name as team, t.id as team_id from invites i join teams t on t.id = i.team_id where i.expires_at > now() and `

func (s *Store) Invites(ctx context.Context, team string) ([]Invite, error) {
	return many[Invite](ctx, s.Pool, inviteColumns+`t.id = $1 order by i.id`, team)
}

func (s *Store) Invite(ctx context.Context, token string) (Invite, error) {
	return one[Invite](ctx, s.Pool, inviteColumns+`i.token_hash = $1`, auth.HashToken(token))
}

func (s *Store) DeleteInvite(ctx context.Context, team, id string) error {
	return changed(ctx, s.Pool, `delete from invites where team_id = $1 and id = $2`, team, id)
}

// AcceptInvite uses the invite up. An existing membership keeps its role.
func (s *Store) AcceptInvite(ctx context.Context, token, user string) (string, error) {
	var team string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var role auth.Role
		err := tx.QueryRow(ctx, `delete from invites where token_hash = $1 and expires_at > now() returning team_id, role`, auth.HashToken(token)).Scan(&team, &role)
		if err == pgx.ErrNoRows {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into members (team_id, user_id, role) values ($1, $2, $3) on conflict do nothing`, team, user, role)
		return err
	})
	return team, err
}

func (s *Store) CreateApp(ctx context.Context, team, name, schedule string) (App, error) {
	a := App{ID: ids.New("app"), TeamID: team, Name: name, Schedule: schedule}
	err := changed(ctx, s.Pool, `
		insert into apps (id, team_id, name, schedule)
		select $1, $2, $3, $4 where (select count(*) from apps where team_id = $2) < 20`, a.ID, team, name, schedule)
	if err == ErrNotFound {
		err = ErrLimit
	}
	return a, err
}

func (s *Store) UpdateApp(ctx context.Context, app, name, schedule string) error {
	return changed(ctx, s.Pool, `update apps set name = $2, schedule = $3 where id = $1`, app, name, schedule)
}

// DeleteApp returns the name of the app that is gone.
func (s *Store) DeleteApp(ctx context.Context, app string) (string, error) {
	return s.deleted(ctx, `delete from apps where id = $1 returning name`, app)
}

func (s *Store) deleted(ctx context.Context, sql string, args ...any) (name string, err error) {
	err = s.Pool.QueryRow(ctx, sql, args...).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Hint       string     `json:"hint"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func (s *Store) CreateKey(ctx context.Context, app, name string) (string, error) {
	token := ids.Token("smp")
	err := changed(ctx, s.Pool, `
		insert into api_keys (id, app_id, name, hint, token_hash)
		select $1, $2, $3, $4, $5 where (select count(*) from api_keys where app_id = $2) < 20`,
		ids.New("key"), app, name, token[len(token)-4:], auth.HashToken(token))
	if err == ErrNotFound {
		err = ErrLimit
	}
	return token, err
}

func (s *Store) Keys(ctx context.Context, app string) ([]APIKey, error) {
	return many[APIKey](ctx, s.Pool, `select id, name, hint, created_at, last_used_at from api_keys where app_id = $1 order by id`, app)
}

// DeleteKey returns the name of the key that is gone.
func (s *Store) DeleteKey(ctx context.Context, app, id string) (string, error) {
	return s.deleted(ctx, `delete from api_keys where app_id = $1 and id = $2 returning name`, app, id)
}

// AppByKey also notes the use, at most once a minute to avoid a write per call.
func (s *Store) AppByKey(ctx context.Context, token string) (string, error) {
	var id, app string
	var stale bool
	err := s.Pool.QueryRow(ctx, `
		select k.id, k.app_id, k.last_used_at is null or k.last_used_at < now() - interval '1 minute'
		from api_keys k join apps a on a.id = k.app_id join teams t on t.id = a.team_id
		where k.token_hash = $1 and (t.expires_at is null or t.expires_at > now())`, auth.HashToken(token)).Scan(&id, &app, &stale)
	if err == pgx.ErrNoRows {
		return "", ErrNotFound
	}
	if err == nil && stale {
		_, err = s.Pool.Exec(ctx, `update api_keys set last_used_at = now() where id = $1`, id)
	}
	return app, err
}

type AuditEntry struct {
	ID      int64     `json:"id"`
	Name    *string   `json:"name"`
	Action  string    `json:"action"`
	Subject string    `json:"subject"`
	At      time.Time `json:"at"`
}

func (s *Store) Audit(ctx context.Context, team, user, action, subject string) error {
	_, err := s.Pool.Exec(ctx, `insert into audit (team_id, user_id, action, subject) values ($1, $2, $3, $4)`, team, user, action, subject)
	return err
}

func (s *Store) AuditLog(ctx context.Context, team string, before int64) ([]AuditEntry, error) {
	return many[AuditEntry](ctx, s.Pool, `
		select a.id, u.name, a.action, a.subject, a.at from audit a left join users u on u.id = a.user_id
		where a.team_id = $1 and ($2::bigint = 0 or a.id < $2) order by a.id desc limit 50`, team, before)
}
