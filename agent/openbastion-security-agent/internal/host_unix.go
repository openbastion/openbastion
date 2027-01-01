//go:build unix

package internal

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const (
	dontWait        = syscall.O_NONBLOCK
	errNotDirectory = syscall.ENOTDIR
)

// alone keeps a second agent off this directory for as long as the process lives: they would contradict
// each other under one key.
func alone(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return fmt.Errorf("another agent runs in %s", dir)
	}
	lock = f
	return nil
}

var lock *os.File // closed, it would let another in

// describe gives who owns a file, its mode, and when the system last changed it or what it says of it.
func describe(_ string, info fs.FileInfo) (uid, mode string, changed time.Time, err error) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", time.Time{}, errors.New("this system does not say enough of its files")
	}
	return strconv.FormatUint(uint64(s.Uid), 10), fmt.Sprintf("%04o", s.Mode&0o7777), changedAt(s), nil
}

// asOwner has a program run with the account and the group that own dir, and with no other group.
func asOwner(cmd *exec.Cmd, dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 { // then it is this account's already, as in tests
		return nil
	}
	owner, known := info.Sys().(*syscall.Stat_t)
	if !known || owner.Uid == 0 || owner.Gid == 0 {
		return fmt.Errorf("%s belongs to root: whoever reads the log would be root", dir)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: owner.Uid, Gid: owner.Gid}}
	return nil
}
