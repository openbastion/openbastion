package main

import (
	"testing"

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
