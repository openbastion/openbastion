package internal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/agenthost"
)

const positionFile = "position.json"

// position is where an agent is, and all it keeps of what it read: no event, no name, no address.
type position struct {
	Last int64 `json:"last"` // the number of the last event the centre acknowledged
	// It begins again after Mark, and leaves out the first Skip events made from there: they were kept.
	Mark   string    `json:"mark"`
	MarkAt time.Time `json:"mark_at"`
	Skip   int64     `json:"skip"`
	// Sending is the batch whose acknowledgement is not known yet, and where the agent is once it is.
	Sending *sending `json:"sending,omitempty"`
}

type sending struct {
	SHA256 string    `json:"sha256"`
	Last   int64     `json:"last"`
	Mark   string    `json:"mark"`
	MarkAt time.Time `json:"mark_at"`
	Skip   int64     `json:"skip"`
}

// loadPosition gives where the agent was. known: false, it never was anywhere, or can no longer tell.
func loadPosition(dir string) (p position, known bool, err error) {
	text, err := os.ReadFile(filepath.Join(dir, positionFile))
	if errors.Is(err, os.ErrNotExist) {
		return position{}, false, nil
	}
	if err != nil {
		return position{}, false, err
	}
	if json.Unmarshal(text, &p) != nil || p.Mark == "" || p.Last < 0 || p.Skip < 0 {
		return position{}, false, nil // said to the centre as a loss
	}
	return p, true, nil
}

func (p position) save(dir string) error {
	text, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, positionFile), append(text, '\n'))
}

// writeFile puts data at path whole or not at all, for its owner only.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*") // 0600
	if err != nil {
		return err
	}
	if err = agenthost.Own(f.Name()); err == nil {
		_, err = f.Write(data)
	}
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
