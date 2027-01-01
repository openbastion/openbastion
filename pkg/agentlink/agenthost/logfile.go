package agenthost

import (
	"os"
	"sync"
)

// maxLog is when the journal starts again, and keeps the previous one beside it.
const maxLog = 10 << 20

// LogFile is the journal of an agent whose system keeps none for a service: Windows and macOS.
type LogFile struct {
	path string
	max  int64

	mu   sync.Mutex
	file *os.File
	size int64
}

// OpenLog adds to the journal at path. Its directory exists: the installation made it.
func OpenLog(path string) (*LogFile, error) {
	l := &LogFile{path: path, max: maxLog}
	return l, l.open()
}

func (l *LogFile) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.file, l.size = f, info.Size()
	return nil
}

// Write adds one line. A journal that cannot start again goes on where it is.
func (l *LogFile) Write(line []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	if l.size > 0 && l.size+int64(len(line)) > l.max {
		_ = l.file.Close() // Windows renames no open file
		l.file = nil
		_ = os.Rename(l.path, l.path+".1")
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.file.Write(line)
	l.size += int64(n)
	return n, err
}
