package domain

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// The protocols of the accounts that open a database (ADR-0237). MySQL and MariaDB speak the same one.
const (
	ProtocolPostgreSQL = "postgresql"
	ProtocolMySQL      = "mysql"
)

// What a session may do to the database of an account (ADR-0237 §13).
const (
	DatabaseReadOnly  = "read_only"
	DatabaseReadWrite = "read_write"
)

// The bounds of each on the name of a database: PostgreSQL counts bytes, MySQL characters.
const (
	maxPostgreSQLNameBytes = 63
	maxMySQLNameCharacters = 64
)

var (
	ErrInvalidDatabaseName = errors.New("a database account names one database: 1 to 63 bytes for PostgreSQL, 1 to 64 characters for MySQL, without control characters")
	ErrInvalidDatabaseMode = errors.New("the database mode is read_only or read_write")
)

// IsDatabase says whether the accounts of protocol open a database, through the Database Proxy.
func IsDatabase(protocol string) bool {
	return protocol == ProtocolPostgreSQL || protocol == ProtocolMySQL
}

// CheckDatabaseName refuses what cannot be the name of a database of protocol. The name is kept as
// written: it is case-sensitive, and may hold spaces.
func CheckDatabaseName(protocol, name string) error {
	tooLong := len(name) > maxPostgreSQLNameBytes
	if protocol == ProtocolMySQL {
		tooLong = utf8.RuneCountInString(name) > maxMySQLNameCharacters
	}
	if name == "" || tooLong || !utf8.ValidString(name) {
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
