package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

func TestEnginesFrom_NothingUnlessNamed(t *testing.T) {
	known := map[string]engine.Engine{"postgresql": &engine.PostgreSQL{}, "mysql": &engine.MySQL{}, "redis": &engine.Redis{}, "mongodb": &engine.MongoDB{}, "sqlserver": &engine.SQLServer{}}
	for value, want := range map[string]int{"": 0, "  ": 0, "postgresql": 1, " postgresql ": 1, "mysql": 1, "redis": 1, "mongodb": 1, "sqlserver": 1, "postgresql, mysql": 2} {
		if got, err := enginesFrom(value, known); err != nil || len(got) != want {
			t.Errorf("%q: %d engines, %v", value, len(got), err)
		}
	}
	for _, value := range []string{"valkey", "mariadb", "postgresql,", "postgresql;x", "all", "PostgreSQL"} {
		if _, err := enginesFrom(value, known); err == nil {
			t.Errorf("%q was taken", value)
		}
	}
}

func TestNativeFrom_ClosedUnlessAllOfItIsRight(t *testing.T) {
	dir := t.TempDir()
	certificate, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	certPEM, keyPEM, _, _, err := pgtest.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{certificate: certPEM, key: keyPEM} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	right := map[string]string{
		"DATABASE_NATIVE_LISTEN": "postgresql=0.0.0.0:5432", "DATABASE_NATIVE_PUBLIC_ENDPOINT": "postgresql=" + pgtest.ServerName + ":15432",
		"DATABASE_NATIVE_TLS_CERT_FILE": certificate, "DATABASE_NATIVE_TLS_KEY_FILE": key,
	}
	with := func(changes map[string]string) func(string) string {
		return func(name string) string {
			if value, ok := changes[name]; ok {
				return value
			}
			return right[name]
		}
	}
	s, err := nativeFrom(with(nil))
	if err != nil || len(s.doors) != 1 || s.doors[0] != (nativeDoor{"postgresql", "0.0.0.0:5432", pgtest.ServerName + ":15432"}) {
		t.Fatalf("%+v %v", s.doors, err)
	}
	if s, err := nativeFrom(func(string) string { return "" }); err != nil || len(s.doors) != 0 {
		t.Fatalf("nothing asked: %+v %v", s.doors, err)
	}
	for name, c := range map[string]struct{ variable, value, says string }{
		"no engine":              {"DATABASE_NATIVE_LISTEN", "0.0.0.0:5432", "engine=host:port"},
		"an engine not served":   {"DATABASE_NATIVE_LISTEN", "oracle=0.0.0.0:1521", "not served"},
		"the same twice":         {"DATABASE_NATIVE_LISTEN", "postgresql=:5432,postgresql=:5433", "once for each engine"},
		"no port":                {"DATABASE_NATIVE_LISTEN", "postgresql=0.0.0.0", "engine=host:port"},
		"port zero":              {"DATABASE_NATIVE_LISTEN", "postgresql=0.0.0.0:0", "engine=host:port"},
		"an endpoint alone":      {"DATABASE_NATIVE_LISTEN", "", "DATABASE_NATIVE_LISTEN does not"},
		"no endpoint":            {"DATABASE_NATIVE_PUBLIC_ENDPOINT", "", "must give postgresql=host:port"},
		"an endpoint of no host": {"DATABASE_NATIVE_PUBLIC_ENDPOINT", "postgresql=:5432", "must give postgresql=host:port"},
		"another host":           {"DATABASE_NATIVE_PUBLIC_ENDPOINT", "postgresql=other.example.test:5432", "is not for the host"},
		"no certificate":         {"DATABASE_NATIVE_TLS_CERT_FILE", "", "DATABASE_NATIVE_TLS_CERT_FILE"},
		"another key":            {"DATABASE_NATIVE_TLS_KEY_FILE", certificate, "DATABASE_NATIVE_TLS_KEY_FILE"},
	} {
		if _, err := nativeFrom(with(map[string]string{c.variable: c.value})); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
