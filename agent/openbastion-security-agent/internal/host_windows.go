package internal

import (
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/openbastion/openbastion/pkg/agentlink/agenthost"
)

// Where an installed agent has its key, and what it writes.
const (
	DefaultDir   = `C:\ProgramData\OpenBastion Security Agent`
	DefaultState = DefaultDir + `\state`
	DefaultKeys  = ""
	DefaultLog   = "" // its journal is read without help

	hostSettle    = 3 * time.Second
	hostNoJournal = "this account must be a member of Event Log Readers"

	dontWait                      = 0
	errNotDirectory syscall.Errno = 267
)

// Harden keeps the key of this process out of a crash report.
func Harden() error { return agenthost.Harden() }

func hostNow() time.Time { return time.Now() }

func hostJournal(string) journal { return windowsJournal() }

// hostAccounts: Windows says in its log what becomes of its accounts.
func hostAccounts(string) ([]account, []accountGroup, error) {
	return nil, nil, errElsewhere
}

// alone keeps a second agent off this directory for as long as the process lives: they would contradict
// each other under one key.
func alone(dir string) error {
	name, err := syscall.UTF16PtrFromString(filepath.Join(dir, ".lock"))
	if err != nil {
		return err
	}
	// Shared with nobody, and closed with the process.
	_, err = syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, syscall.Errno(32)) { // ERROR_SHARING_VIOLATION
		return fmt.Errorf("another agent runs in %s", dir)
	}
	return err
}

var getFileInformation = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileInformationByHandleEx")

// describe gives when the system last changed a file or what it says of it. Who owns it, and who may open
// it, is not for this account to read.
func describe(path string, _ fs.FileInfo) (uid, mode string, changed time.Time, err error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", "", time.Time{}, err
	}
	const readAttributes, backupSemantics = 0x80, 0x02000000
	h, err := syscall.CreateFile(name, readAttributes, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|4, nil, syscall.OPEN_EXISTING, backupSemantics, 0)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) { // the keys of the administrators are for them only
		changed, err = listed(path)
		return "", "", changed, err
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer syscall.CloseHandle(h)
	var basic struct {
		created, accessed, written, changed int64
		attributes                          uint32
		_                                   uint32
	}
	if ok, _, err := getFileInformation.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&basic)), unsafe.Sizeof(basic)); ok == 0 {
		return "", "", time.Time{}, err
	}
	at := syscall.Filetime{LowDateTime: uint32(basic.changed), HighDateTime: uint32(basic.changed >> 32)}
	return "", "", time.Unix(0, at.Nanoseconds()), nil
}

// listed gives when the system last changed a file, as its directory says it: whoever lists one is told.
func listed(path string) (time.Time, error) {
	name, err := syscall.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return time.Time{}, err
	}
	const listDirectory, backupSemantics, idBothDirectoryInfo = 0x1, 0x02000000, 10
	h, err := syscall.CreateFile(name, listDirectory, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|4, nil, syscall.OPEN_EXISTING, backupSemantics, 0)
	if err != nil {
		return time.Time{}, err
	}
	defer syscall.CloseHandle(h)
	entries := make([]uint64, 8<<10) // aligned, as Windows wants it
	text := unsafe.Slice((*byte)(unsafe.Pointer(&entries[0])), len(entries)*8)
	for {
		if ok, _, err := getFileInformation.Call(uintptr(h), idBothDirectoryInfo, uintptr(unsafe.Pointer(&entries[0])), uintptr(len(text))); ok == 0 {
			if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
				err = fs.ErrNotExist
			}
			return time.Time{}, err
		}
		if changed, found := directoryEntry(text, filepath.Base(path)); found {
			return changed, nil
		}
	}
}

func asOwner(*exec.Cmd, string) error { return errors.ErrUnsupported } // its journal is read without help
