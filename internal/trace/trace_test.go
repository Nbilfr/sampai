package trace

import (
	"io"
	"log/slog"
	"testing"
)

func TestDescribe(t *testing.T) {
	for sql, want := range map[string][2]string{
		"select pg_notify($1, $2)": {"SELECT", ""},
		"select extract(epoch from now()) from messages where type = 'from rahasia'":                         {"SELECT", "messages"},
		"insert into users (id) values ($1)":                                                                 {"INSERT", "users"},
		"update deliveries set a = 1 from messages":                                                          {"UPDATE", "deliveries"},
		"with due as (select id from deliveries) update deliveries d set a = 1 from due where d.id = due.id": {"UPDATE", "deliveries"},
		"delete from messages where id in (select id from messages where created_at < now())":                {"DELETE", "messages"},
		"begin": {}, "listen sampai_kerja": {}, "": {},
	} {
		if op, table := describe(sql); op != want[0] || table != want[1] {
			t.Errorf("%q: got %q %q, want %v", sql, op, table, want)
		}
	}
}

func TestOnlyTheOwnSiteSends(t *testing.T) {
	home, log := Home{"asli.vercel.app", "https://telusur.example"}, slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, c := range []struct {
		env, site string
		on        bool
	}{{"", "", false}, {"preview", "asli.vercel.app", false}, {"production", "salinan.vercel.app", false}, {"production", "asli.vercel.app", true}} {
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
		t.Setenv("VERCEL_ENV", c.env)
		t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", c.site)
		if tr, err := FromEnv("x", home, log); err != nil || (tr != nil) != c.on {
			t.Errorf("%+v: got %v, %v", c, tr, err)
		}
	}
}
