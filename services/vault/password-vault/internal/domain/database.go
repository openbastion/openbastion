package domain

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// The protocols of the accounts that open a database (ADR-0237). MySQL and MariaDB speak the same one,
// and so do Redis and Valkey.
const (
	ProtocolPostgreSQL = "postgresql"
	ProtocolMySQL      = "mysql"
	ProtocolRedis      = "redis"
	ProtocolMongoDB    = "mongodb"
	ProtocolSQLServer  = "sqlserver"
)

// ProtocolKubernetes is the protocol of the accounts that open a shell in a pod (ADR-0238).
const ProtocolKubernetes = "kubernetes"

// What a session may do to the database of an account (ADR-0237 §13).
const (
	DatabaseReadOnly  = "read_only"
	DatabaseReadWrite = "read_write"
)

// Who the sessions of a database account are on the target (ADR-0240).
const (
	DatabaseShared     = "shared"
	DatabasePerSession = "per_session"
)

// The bounds of each on the name of a database: PostgreSQL counts bytes, MySQL characters. Those of
// Redis are numbers, MongoDB has characters it does not take, and SQL Server counts UTF-16 units.
const (
	maxPostgreSQLNameBytes = 63
	maxMySQLNameCharacters = 64
	maxRedisNumberDigits   = 9
	maxMongoDBNameBytes    = 63
	maxSQLServerNameUnits  = 128
	notInMongoDBName       = `/\. "$*<>:|?`
)

var (
	ErrInvalidDatabaseName    = errors.New("a database account names one database: 1 to 63 bytes for PostgreSQL, 1 to 64 characters for MySQL, without control characters; its number for Redis, from 0; 1 to 63 bytes for MongoDB, without spaces nor any of / \\ . \" $ * < > : | ?; 1 to 128 characters for SQL Server")
	ErrInvalidDatabaseProfile = errors.New("the profile is the name of a PostgreSQL role: 1 to 63 bytes, without control characters")
	ErrInvalidDatabaseMode    = errors.New("the database mode is read_only or read_write")
)

// IsDatabase says whether the accounts of protocol open a database, through the Database Proxy.
func IsDatabase(protocol string) bool {
	return protocol == ProtocolPostgreSQL || protocol == ProtocolMySQL || protocol == ProtocolRedis || protocol == ProtocolMongoDB || protocol == ProtocolSQLServer
}

// CheckDatabaseName refuses what cannot be the name of a database of protocol. The name is kept as
// written: it is case-sensitive, and may hold spaces.
func CheckDatabaseName(protocol, name string) error {
	if protocol == ProtocolRedis {
		if name == "" || len(name) > maxRedisNumberDigits || strings.Trim(name, "0123456789") != "" || (name[0] == '0' && name != "0") {
			return ErrInvalidDatabaseName
		}
		return nil
	}
	if protocol == ProtocolMongoDB && (len(name) > maxMongoDBNameBytes || strings.ContainsAny(name, notInMongoDBName)) {
		return ErrInvalidDatabaseName
	}
	tooLong := len(name) > maxPostgreSQLNameBytes
	switch protocol {
	case ProtocolMySQL:
		tooLong = utf8.RuneCountInString(name) > maxMySQLNameCharacters
	case ProtocolSQLServer:
		tooLong = len(utf16.Encode([]rune(name))) > maxSQLServerNameUnits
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

// CheckDatabaseProfile refuses what cannot be the name of a PostgreSQL role. It is kept as written.
func CheckDatabaseProfile(name string) error {
	if CheckDatabaseName(ProtocolPostgreSQL, name) != nil { // the same rule holds for every name there
		return ErrInvalidDatabaseProfile
	}
	return nil
}

// ValidDatabaseMode says whether mode is one of the two.
func ValidDatabaseMode(mode string) bool {
	return mode == DatabaseReadOnly || mode == DatabaseReadWrite
}
