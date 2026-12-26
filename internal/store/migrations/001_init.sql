create table users (
  id text primary key,
  email text unique,               -- lower case; null for guests
  name text not null,
  password_hash text not null default '',
  created_at timestamptz not null default now()
);

create table sessions (
  token_hash bytea primary key,
  user_id text not null references users on delete cascade,
  expires_at timestamptz not null
);
create index on sessions (user_id);
create index on sessions (expires_at);

create table teams (
  id text primary key,
  name text not null,
  expires_at timestamptz,          -- set for guest teams only
  created_at timestamptz not null default now()
);
create index on teams (expires_at) where expires_at is not null;

create table members (
  team_id text not null references teams on delete cascade,
  user_id text not null references users on delete cascade,
  role text not null check (role in ('pemilik', 'pengelola', 'pengembang', 'pembaca')),
  joined_at timestamptz not null default now(),
  primary key (team_id, user_id)
);
create index on members (user_id);

create table invites (
  id text primary key,
  token_hash bytea not null unique,
  team_id text not null references teams on delete cascade,
  role text not null check (role in ('pengelola', 'pengembang', 'pembaca')),
  created_by text references users on delete set null,
  expires_at timestamptz not null
);
create index on invites (team_id);

create table apps (
  id text primary key,
  team_id text not null references teams on delete cascade,
  name text not null,
  schedule text not null check (schedule in ('standar', 'cepat')),
  created_at timestamptz not null default now()
);
create index on apps (team_id);

create table api_keys (
  id text primary key,
  app_id text not null references apps on delete cascade,
  name text not null,
  hint text not null,
  token_hash bytea not null unique,
  created_at timestamptz not null default now(),
  last_used_at timestamptz
);
create index on api_keys (app_id);

create table endpoints (
  id text primary key,
  app_id text not null references apps on delete cascade,
  url text not null,
  description text not null default '',
  event_types text[] not null default '{}',  -- empty means every type
  status text not null default 'belum' check (status in ('belum', 'aktif', 'jeda', 'mati')),
  status_reason text not null default '',
  secret bytea not null,
  old_secret bytea,
  old_secret_until timestamptz,
  max_concurrency int not null default 5 check (max_concurrency between 1 and 50),
  failures int not null default 0,           -- in a row
  trips int not null default 0,              -- breaker openings in a row
  open_until timestamptz,                    -- null means the breaker is closed
  failing_since timestamptz,
  last_claimed_at timestamptz not null default 'epoch',
  created_at timestamptz not null default now()
);
create index on endpoints (app_id);
create index on endpoints (last_claimed_at) where status = 'aktif';

create table messages (
  id text primary key,
  app_id text not null references apps on delete cascade,
  event_type text not null,
  body bytea not null,                       -- exactly the bytes that are signed and sent
  idempotency_key text,
  request_hash bytea,
  created_at timestamptz not null default now(),
  unique (app_id, idempotency_key)
);
create index on messages (app_id, id desc);
create index on messages (created_at);

create table deliveries (
  id text primary key,
  app_id text not null references apps on delete cascade,
  message_id text not null references messages on delete cascade,
  endpoint_id text not null references endpoints on delete cascade,
  status text not null default 'menunggu' check (status in ('menunggu', 'mengirim', 'sampai', 'gagal', 'batal')),
  attempts int not null default 0,
  step int not null default 0,               -- position in the retry schedule
  next_at timestamptz not null default now(),
  lease uuid,
  lease_until timestamptz,
  finished_at timestamptz,
  created_at timestamptz not null default now(),
  unique (message_id, endpoint_id)
);
create index deliveries_due on deliveries (endpoint_id, next_at, id) where status = 'menunggu';
create index deliveries_leased on deliveries (endpoint_id, lease_until) where status = 'mengirim';
create index deliveries_endpoint on deliveries (endpoint_id, id desc);
create index deliveries_failed on deliveries (app_id, id desc) where status = 'gagal';

create table attempts (
  id bigint generated always as identity primary key,
  delivery_id text not null references deliveries on delete cascade,
  app_id text not null references apps on delete cascade,
  endpoint_id text not null references endpoints on delete cascade,
  number int not null,
  started_at timestamptz not null,
  duration_ms int not null,
  status_code int,
  error text not null default '',            -- machine-readable, empty on any HTTP response
  response text not null default '',
  ok boolean not null
);
create index on attempts (delivery_id, id);
create index on attempts (app_id, started_at desc);
create index on attempts (endpoint_id, started_at desc);

-- Built-in receivers that people can point an endpoint at to see it work.
create table receivers (
  token text primary key,
  app_id text not null references apps on delete cascade,
  endpoint_id text not null unique references endpoints on delete cascade,
  mode text not null default 'terima' check (mode in ('terima', 'tolak', 'lambat', 'sibuk', 'acak'))
);
create index on receivers (app_id);

create table receipts (
  id bigint generated always as identity primary key,
  token text not null references receivers on delete cascade,
  webhook_id text not null,
  event_type text not null,
  signature_ok boolean not null,
  repeat boolean not null,
  responded int not null,
  at timestamptz not null default now()
);
create index on receipts (token, id desc);

create table audit (
  id bigint generated always as identity primary key,
  team_id text not null references teams on delete cascade,
  user_id text references users on delete set null,
  action text not null,
  subject text not null default '',
  at timestamptz not null default now()
);
create index on audit (team_id, id desc);

create table usage (
  team_id text not null references teams on delete cascade,
  day date not null,
  messages int not null,
  primary key (team_id, day)
);
