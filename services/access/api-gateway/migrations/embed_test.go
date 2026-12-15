package migrations

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/migrate"
)

func TestEmbeddedMigrationsAreContinuousAndNumbered(t *testing.T) {
	loaded, err := migrate.Load(Files)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Version != 1 || loaded[0].Name != "001_snippets.sql" {
		t.Fatalf("unexpected Gateway migrations: %+v", loaded)
	}
}
