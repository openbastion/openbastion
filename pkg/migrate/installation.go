package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"regexp"
)

// InstallationEnv names the installation a process belongs to (ADR-0239): one client, one installation.
// The first named process to open a database gives it its name; from then on, a process of another
// installation, or of none, is refused before anything is read or written.
const InstallationEnv = "INSTALLATION_NAME"

var installationName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// ErrOtherInstallation: the database holds the data of another installation.
var ErrOtherInstallation = errors.New("this database belongs to another installation")

const createInstallation = `CREATE TABLE IF NOT EXISTS openbastion_installation (
	only_row  BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (only_row),
	name      TEXT        NOT NULL,
	named_at  TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// installationFromEnv is the name configured, "" for none.
func installationFromEnv() (string, error) {
	name := os.Getenv(InstallationEnv)
	if name != "" && !installationName.MatchString(name) {
		return "", fmt.Errorf("%s %q must be 1 to 40 lowercase letters, digits and dashes, with no dash at either end", InstallationEnv, name)
	}
	return name, nil
}

// claim ties the database to the installation, or refuses it.
func claim(ctx context.Context, conn *sql.Conn, name string) error {
	if name != "" {
		// Two processes that start together: one writes, both read what was written.
		if _, err := conn.ExecContext(ctx, `INSERT INTO openbastion_installation (name) VALUES ($1) ON CONFLICT DO NOTHING`, name); err != nil {
			return fmt.Errorf("naming the installation of the database: %w", err)
		}
	}
	var owner string
	switch err := conn.QueryRowContext(ctx, `SELECT name FROM openbastion_installation`).Scan(&owner); {
	case errors.Is(err, sql.ErrNoRows):
		return nil // never named, and neither is this process
	case err != nil:
		return fmt.Errorf("reading the installation of the database: %w", err)
	case owner == name:
		return nil
	case name == "":
		return fmt.Errorf("%w: it is %q, and %s is not set", ErrOtherInstallation, owner, InstallationEnv)
	}
	return fmt.Errorf("%w: it is %q, and %s is %q", ErrOtherInstallation, owner, InstallationEnv, name)
}
