package pgwire

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrStartupParameter: the client asks for something at startup that is never passed on.
var ErrStartupParameter = errors.New("unsupported startup parameter")

// StartupRequest is what a native client says of itself, judged: who it wants to be, and how it wants
// values to be written. Nothing else of what it says reaches the target.
type StartupRequest struct {
	User            string
	Database        string
	ApplicationName string
	// Parameters are those to pass on: the presentation of dates, times and floats, which the common
	// drivers set at startup.
	Parameters map[string]string
}

// ReadStartupRequest refuses what it does not know: "options", "replication", "role", "search_path" and
// the extensions of libpq among others.
func ReadStartupRequest(params map[string]string) (StartupRequest, error) {
	r := StartupRequest{User: params["user"], Database: params["database"], Parameters: map[string]string{}}
	if r.Database == "" {
		r.Database = r.User // the protocol's own default
	}
	for name, value := range params {
		ok := true
		// PostgreSQL ignores the case of its settings, and drivers do not agree on it. The same one twice
		// is refused: which of the two would count is not said.
		setting := strings.ToLower(name)
		if _, twice := r.Parameters[setting]; twice {
			return StartupRequest{}, fmt.Errorf("%w %q, given twice", ErrStartupParameter, printable(name))
		}
		switch setting {
		case "user", "database", "application_name", "fallback_application_name", "client_encoding":
			setting = name // these are read by their exact name
		}
		switch setting {
		case "user":
		case "database":
		case "application_name", "fallback_application_name":
			ok = validApplicationName(value)
		case "client_encoding":
			ok = strings.EqualFold(value, "UTF8") || strings.EqualFold(value, "UTF-8")
		case "datestyle":
			style, order, _ := strings.Cut(value, ",")
			order = strings.TrimSpace(order)
			ok = strings.EqualFold(style, "ISO") && (order == "" || strings.EqualFold(order, "MDY") || strings.EqualFold(order, "DMY") || strings.EqualFold(order, "YMD"))
			r.Parameters[setting] = value
		case "timezone":
			ok = validTimeZone(value)
			r.Parameters[setting] = value
		case "extra_float_digits":
			digits, err := strconv.Atoi(value)
			ok = err == nil && digits >= -15 && digits <= 3
			r.Parameters[setting] = value
		default:
			ok = false
		}
		if !ok {
			return StartupRequest{}, fmt.Errorf("%w %q", ErrStartupParameter, printable(name))
		}
	}
	if r.User == "" {
		return StartupRequest{}, fmt.Errorf("%w: no user", ErrMalformedPacket)
	}
	if r.ApplicationName = params["application_name"]; r.ApplicationName == "" {
		r.ApplicationName = params["fallback_application_name"]
	}
	return r, nil
}

// Matches says whether the client asks for the role and the database of the account, exactly.
func (r StartupRequest) Matches(user, database string) bool {
	return user != "" && database != "" && r.User == user && r.Database == database
}

func validApplicationName(value string) bool {
	if len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func validTimeZone(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/_+-:", r) {
			return false
		}
	}
	return true
}

// printable is the beginning of a name, as it may be said back.
func printable(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '?'
		}
		return r
	}, name)
	return name[:min(len(name), 63)]
}
