// Package workbench is the channel between a database workbench in the browser, the API Gateway and
// the Database Proxy (ADR-0237): JSON messages over a WebSocket, all bounded. The browser sends the
// text of a statement; it never names a target, an account or a database.
package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// BrowserSubprotocol is negotiated between the browser and the API Gateway.
	BrowserSubprotocol = "openbastion.workbench.v1"
	// ProxySubprotocol is negotiated only between the API Gateway and the Database Proxy.
	ProxySubprotocol = "openbastion.database-workbench.v1"

	// MaxStatementBytes is the Command Recorder's own bound: what is longer could not be recorded.
	MaxStatementBytes = 256 << 10
	// MaxRequestBytes holds the longest statement, however JSON escapes it.
	MaxRequestBytes = 6*MaxStatementBytes + 4<<10
	// MaxResultBytes bounds the values of a result, as JSON writes them.
	MaxResultBytes = 4 << 20
	// MaxCellBytes bounds one value.
	MaxCellBytes = 64 << 10
	// MaxResponseBytes holds them with what goes around: columns, notices, an error.
	MaxResponseBytes = MaxResultBytes + 1<<20

	MaxConnectionsPerSession = 4
	MaxTimeoutSeconds        = 15 * 60

	HandshakeTimeoutSeconds = 5
	// ReadyTimeoutSeconds leaves the proxy the time to obtain the credential and open the target.
	ReadyTimeoutSeconds = 20
	MaxControlBytes     = 512

	maxIDBytes   = 64
	maxNameBytes = 63 // of an identifier of PostgreSQL
	maxKeyBytes  = 4 << 10
	// maxCollectionBytes is the bound of MongoDB, its database included.
	maxCollectionBytes = 255
)

// ErrMalformed is a message that is not one of the contract's.
var ErrMalformed = errors.New("workbench: malformed message")

// The requests of the browser.
const (
	TypeQuery   = "query"
	TypeExplore = "explore"
	TypeCancel  = "cancel"
)

// What the explorer reads.
const (
	ExploreSchemas     = "schemas"
	ExploreRelations   = "relations"
	ExploreColumns     = "columns"
	ExploreIndexes     = "indexes"
	ExploreConstraints = "constraints"

	// Of a key-value target.
	ExploreKeys      = "keys"
	ExploreKeyType   = "key_type"
	ExploreKeyExpiry = "key_expiry"
	ExploreKeyValue  = "key_value"

	// Of a target of documents.
	ExploreCollections       = "collections"
	ExploreCollectionIndexes = "collection_indexes"
)

// Request is one message of the browser. ID is the browser's own, given back with the answer.
type Request struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	// Of a query.
	Text           string `json:"text,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
	// Of the explorer.
	What     string `json:"what,omitempty"`
	Schema   string `json:"schema,omitempty"`
	Relation string `json:"relation,omitempty"`
	// Of the explorer of keys. Key is written as an argument of a command, which can name any bytes;
	// Cursor is where the last read stopped.
	Prefix string `json:"prefix,omitempty"`
	Key    string `json:"key,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	// Of the explorer of collections.
	Collection string `json:"collection,omitempty"`
}

// The types of key the explorer reads.
var keyKinds = []string{"string", "hash", "list", "set", "zset", "stream"}

// DecodeRequest reads a request, whole or not at all: no unknown field, no field twice, nothing that
// belongs to another type.
func DecodeRequest(data []byte) (Request, error) {
	var r Request
	if len(data) > MaxRequestBytes || !utf8.Valid(data) || strict(data, &r) != nil || !validID(r.ID) {
		return Request{}, ErrMalformed
	}
	query := r.Text != "" || r.TimeoutSeconds != 0
	relations, keys := r.Schema != "" || r.Relation != "", r.Prefix != "" || r.Key != "" || r.Kind != "" || r.Cursor != ""
	explore := r.What != "" || relations || keys || r.Collection != ""
	ok := false
	switch r.Type {
	case TypeQuery:
		ok = !explore && r.Text != "" && r.TimeoutSeconds >= 0 && r.TimeoutSeconds <= MaxTimeoutSeconds
	case TypeCancel:
		ok = !explore && !query
	case TypeExplore:
		if query || len(r.Schema) > maxNameBytes || len(r.Relation) > maxNameBytes || len(r.Prefix) > maxKeyBytes || len(r.Key) > maxKeyBytes || !validCursor(r.Cursor) || len(r.Collection) > maxCollectionBytes {
			break
		}
		switch r.What {
		case ExploreKeys, ExploreKeyType, ExploreKeyExpiry, ExploreKeyValue:
			if relations || r.Collection != "" {
				return Request{}, ErrMalformed
			}
		case ExploreCollections, ExploreCollectionIndexes:
			if relations || keys {
				return Request{}, ErrMalformed
			}
		default:
			if keys || r.Collection != "" {
				return Request{}, ErrMalformed
			}
		}
		switch r.What {
		case ExploreSchemas:
			ok = r.Schema == "" && r.Relation == ""
		case ExploreRelations:
			ok = r.Schema != "" && r.Relation == ""
		case ExploreColumns, ExploreIndexes, ExploreConstraints:
			ok = r.Schema != "" && r.Relation != ""
		case ExploreKeys:
			ok = r.Key == "" && r.Kind == ""
		case ExploreKeyType, ExploreKeyExpiry:
			ok = r.Key != "" && r.Prefix == "" && r.Kind == "" && r.Cursor == ""
		case ExploreKeyValue:
			ok = r.Key != "" && r.Prefix == "" && slices.Contains(keyKinds, r.Kind)
		case ExploreCollections:
			ok = r.Collection == ""
		case ExploreCollectionIndexes:
			ok = r.Collection != ""
		}
	}
	if !ok {
		return Request{}, ErrMalformed
	}
	return r, nil
}

func validID(id string) bool {
	if id == "" || len(id) > maxIDBytes {
		return false
	}
	for _, b := range []byte(id) {
		if (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') && (b < '0' || b > '9') && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

// validCursor: a number, or the identifier of an entry of a stream, which is two.
func validCursor(cursor string) bool {
	first, second, two := strings.Cut(cursor, "-")
	digits := func(s string) bool { return s != "" && len(s) <= 20 && strings.Trim(s, "0123456789") == "" }
	return cursor == "" || (digits(first) && (!two || digits(second)))
}

func strict(data []byte, target any) error {
	keys := json.NewDecoder(bytes.NewReader(data))
	if token, err := keys.Token(); err != nil || token != json.Delim('{') {
		return ErrMalformed
	}
	seen := map[string]bool{}
	for keys.More() {
		token, err := keys.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return ErrMalformed
		}
		seen[key] = true
		var value json.RawMessage
		if keys.Decode(&value) != nil {
			return ErrMalformed
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(target) != nil {
		return ErrMalformed
	}
	if _, err := dec.Token(); err != io.EOF {
		return ErrMalformed
	}
	return nil
}

// The messages of the proxy.
const (
	TypeReady  = "ready"
	TypeResult = "result"
	TypeEnd    = "end"
)

// Ready is the first message of the proxy, once the target is open. Mode is for the whole connection.
type Ready struct {
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	Mode     string `json:"mode"`
	Version  string `json:"version"`
}

// End is the last one. Code is a stable word.
type End struct {
	Type string `json:"type"`
	Code string `json:"code"`
}

// Column of a result.
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Failure is what the database said of a statement it refused.
type Failure struct {
	Message  string `json:"message"`
	Detail   string `json:"detail,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Position int    `json:"position,omitempty"`
}

// Result answers a request. Every value is text, as the database writes it, or null: no number is
// rounded on the way. Cut names the values that are not whole, by row and column; Quoted those that
// are not text, written as an argument of a command. Next is where a scan goes on.
type Result struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	State      string `json:"state"`
	Code       string `json:"code,omitempty"`
	DurationMS int64  `json:"durationMs"`
	// Transaction is the state after the statement: idle, open or failed.
	Transaction string      `json:"transaction"`
	Columns     []Column    `json:"columns"`
	Rows        [][]*string `json:"rows"`
	Cut         [][2]int    `json:"cut,omitempty"`
	Quoted      [][2]int    `json:"quoted,omitempty"`
	Truncated   bool        `json:"truncated"`
	RowCount    int64       `json:"rowCount"`
	Tag         string      `json:"tag,omitempty"`
	Next        string      `json:"next,omitempty"`
	Notices     []string    `json:"notices,omitempty"`
	Failure     *Failure    `json:"failure,omitempty"`
}
