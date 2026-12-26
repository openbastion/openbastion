//go:build unix

package mtls

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// listenSocket opens the Unix socket at path (ADR-0235, point 6). The deployment makes the
// directory, whose permissions say who may put a socket there; anyone else able to write to it
// could take the service's place. mutual TLS would still unmask them: this is the first barrier.
func listenSocket(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("the directory of the socket must exist: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm()&0o002 != 0 {
		return nil, fmt.Errorf("%s (%s) must be a directory that only its owner and group can write to", dir, info.Mode())
	}
	// The lock says whether another instance is alive, which the socket's file does not: it
	// outlives a process that was killed. The system drops the lock with the process.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another running instance holds this socket")
		}
		return nil, fmt.Errorf("locking %s: %w", lock.Name(), err)
	}
	ln, err := bindSocket(path)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return &socketListener{Listener: ln, lock: lock}, nil
}

// bindSocket is called under the lock: a socket found at path is a dead instance's.
func bindSocket(path string) (net.Listener, error) {
	switch info, err := os.Lstat(path); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	case info.Mode().Type() != os.ModeSocket:
		return nil, errors.New("the file there is not a socket, and is left as it is")
	default:
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// socketListener keeps the lock as long as the socket. The lock's file stays: removing it would let
// two instances lock two different files of the same name.
type socketListener struct {
	net.Listener
	lock *os.File
}

func (l *socketListener) Close() error {
	err := l.Listener.Close() // removes the socket, still under the lock
	_ = l.lock.Close()
	return err
}
