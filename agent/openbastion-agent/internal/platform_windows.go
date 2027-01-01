package internal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// What the standard library does not offer of Windows. Every one of them is in a library that Windows itself
// loads from its own directory.
var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	werSetFlags = kernel32.NewProc("WerSetFlags")
	werGetFlags = kernel32.NewProc("WerGetFlags")

	getNamedSecurityInfo = advapi32.NewProc("GetNamedSecurityInfoW")
	setNamedSecurityInfo = advapi32.NewProc("SetNamedSecurityInfoW")
	descriptorToString   = advapi32.NewProc("ConvertSecurityDescriptorToStringSecurityDescriptorW")

	startDispatcher  = advapi32.NewProc("StartServiceCtrlDispatcherW")
	registerHandler  = advapi32.NewProc("RegisterServiceCtrlHandlerExW")
	setServiceStatus = advapi32.NewProc("SetServiceStatus")
)

// DefaultDir is where an installed agent has its files.
func DefaultDir() string { return filepath.Join(os.Getenv("ProgramData"), "OpenBastion Agent") }

const (
	werNoHeap = 1
	werNoUI   = 32
)

// Harden keeps the memory of this process, and so its key, out of the reports Windows makes of a crash. An
// administrator can still read it, as on every system; another account cannot open the process.
func Harden() error {
	if code, _, _ := werSetFlags.Call(werNoHeap | werNoUI); code != 0 {
		return fmt.Errorf("keep the memory out of crash reports: %#x", code)
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	var flags uint32
	if code, _, _ := werGetFlags.Call(uintptr(self), uintptr(unsafe.Pointer(&flags))); code != 0 || flags&werNoHeap == 0 {
		return fmt.Errorf("the memory remains in crash reports (%#x, %#x)", code, flags)
	}
	return nil
}

// private refuses a key that others than the administrators and this account can open.
func private(path string) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	const file, ownerAndList = 1, 1 | 4
	var descriptor uintptr
	if code, _, _ := getNamedSecurityInfo.Call(uintptr(unsafe.Pointer(name)), file, ownerAndList, 0, 0, 0, 0, uintptr(unsafe.Pointer(&descriptor))); code != 0 {
		return &os.PathError{Op: "read the access list of", Path: path, Err: syscall.Errno(code)}
	}
	defer syscall.LocalFree(syscall.Handle(descriptor))
	var text *uint16
	var size uint32
	if ok, _, err := descriptorToString.Call(descriptor, 1, ownerAndList, uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return &os.PathError{Op: "read the access list of", Path: path, Err: err}
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(text)))

	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	me, err := user.User.Sid.String()
	if err != nil {
		return err
	}
	if err := confined(syscall.UTF16ToString(unsafe.Slice(text, size)), me); err != nil {
		return fmt.Errorf("%s can be read by others than the administrators and the agent: %w", path, err)
	}
	return nil
}

// own gives the file to the administrators. Windows may give it to the one who enrols: the owner of a file
// can always open it, and that person may not stay an administrator. Without the rights of one, the file
// remains its author's, who is then the only one to run this agent.
func own(path string) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	administrators, err := syscall.StringToSid("S-1-5-32-544")
	if err != nil {
		return err
	}
	const file, owner, errorAccessDenied, errorInvalidOwner = 1, 1, 5, 1307
	code, _, _ := setNamedSecurityInfo.Call(uintptr(unsafe.Pointer(name)), file, owner, uintptr(unsafe.Pointer(administrators)), 0, 0, 0)
	if code != 0 && code != errorAccessDenied && code != errorInvalidOwner {
		return &os.PathError{Op: "give to the administrators", Path: path, Err: syscall.Errno(code)}
	}
	return nil
}

const (
	serviceOwnProcess = 0x10

	stateStopped     = 1
	stateStopPending = 3
	stateRunning     = 4

	controlStop        = 1
	controlInterrogate = 4
	controlShutdown    = 5

	errorCallNotImplemented     = 120
	errorNotStartedByTheManager = 1063
	errorServiceSpecific        = 1066
)

type serviceStatus struct {
	kind, state, accepts, exitCode, specificExitCode, checkPoint, waitHint uint32
}

type serviceEntry struct {
	name *uint16
	main uintptr
}

// RunService runs work until ctx ends or, when the service manager started this process, until it is told
// to stop. Started by a person, in a console, work simply runs.
func RunService(ctx context.Context, work func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	name, err := syscall.UTF16PtrFromString(ServiceName)
	if err != nil {
		return err
	}
	var handle uintptr
	status := serviceStatus{kind: serviceOwnProcess}
	say := func(state, accepts uint32) {
		status.state, status.accepts, status.waitHint = state, accepts, 0
		if state == stateStopPending {
			status.waitHint = 15000
		}
		_, _, _ = setServiceStatus.Call(handle, uintptr(unsafe.Pointer(&status)))
	}
	handler := syscall.NewCallback(func(control, _, _, _ uintptr) uintptr {
		switch control {
		case controlStop, controlShutdown:
			cancel() // the service says itself that it stops: one thread speaks to the manager
			return 0
		case controlInterrogate:
			return 0
		}
		return errorCallNotImplemented
	})
	var failed error
	serviceMain := syscall.NewCallback(func(_, _ uintptr) uintptr {
		if handle, _, failed = registerHandler.Call(uintptr(unsafe.Pointer(name)), handler, 0); handle == 0 {
			return 0
		}
		say(stateRunning, controlStopAndShutdown)
		ended := make(chan error, 1)
		go func() { ended <- work(ctx) }()
		select {
		case failed = <-ended:
		case <-ctx.Done():
			say(stateStopPending, 0)
			failed = <-ended
		}
		if failed != nil { // the manager then does what the installation said of a failure
			status.exitCode, status.specificExitCode = errorServiceSpecific, 1
		}
		say(stateStopped, 0)
		return 0
	})
	table := [2]serviceEntry{{name, serviceMain}}
	if ok, _, err := startDispatcher.Call(uintptr(unsafe.Pointer(&table[0]))); ok == 0 {
		if errors.Is(err, syscall.Errno(errorNotStartedByTheManager)) {
			return work(ctx)
		}
		return fmt.Errorf("the service manager: %w", err)
	}
	return failed
}

const controlStopAndShutdown = 1 | 4 // SERVICE_ACCEPT_STOP, SERVICE_ACCEPT_SHUTDOWN
