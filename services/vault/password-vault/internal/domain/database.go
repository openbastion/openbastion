package domain

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// ProtocolPostgreSQL is the protocol of an account that opens a PostgreSQL database (ADR-0237).
const ProtocolPostgreSQL = "postgresql"

// What a session may do to the database of an account (ADR-0237 §13).
const (
	DatabaseReadOnly  = "read_only"
	DatabaseReadWrite = "read_write"
)

// MaxDatabaseNameBytes is PostgreSQL's own bound on an identifier.
const MaxDatabaseNameBytes = 63

var (
	ErrInvalidDatabaseName = errors.New("a database account names one database: 1 to 63 bytes, without control characters")
	ErrInvalidDatabaseMode = errors.New("the database mode is read_only or read_write")
)

// IsDatabase says whether the accounts of protocol open a database, through the Database Proxy.
func IsDatabase(protocol string) bool { return protocol == ProtocolPostgreSQL }

// CheckDatabaseName refuses what cannot be the name of a database. The name is kept as written:
// PostgreSQL's are case-sensitive, and may hold spaces.
func CheckDatabaseName(name string) error {
	if name == "" || len(name) > MaxDatabaseNameBytes || !utf8.ValidString(name) {
		return ErrInvalidDatabaseName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrInvalidDatabaseName
		}
	}
	return nil
}

// ValidDatabaseMode says whether mode is one of the two.
func ValidDatabaseMode(mode string) bool {
	return mode == DatabaseReadOnly || mode == DatabaseReadWrite
}
