package mongoclient

import (
	"encoding/json"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ErrStatement: the text is not one command.
var ErrStatement = errors.New("mongodb: the text is not one document of Extended JSON")

// Parse reads a command: one document of Extended JSON, and nothing after it. What it gives is what is
// sent, so that what is looked at in it is what the target runs.
func Parse(text string) (bson.D, error) {
	// The reader of documents stops at the end of the first one, and says nothing of the rest.
	if !json.Valid([]byte(text)) {
		return nil, ErrStatement
	}
	var command bson.D
	if err := bson.UnmarshalExtJSON([]byte(text), false, &command); err != nil || len(command) == 0 {
		return nil, ErrStatement
	}
	seen := map[string]bool{}
	for _, e := range command {
		if seen[e.Key] {
			return nil, ErrStatement
		}
		seen[e.Key] = true
	}
	return command, nil
}
