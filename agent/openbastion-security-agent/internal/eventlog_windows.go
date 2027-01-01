package internal

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"os"
	"syscall"
	"unsafe"
)

var (
	wevtapi   = syscall.NewLazyDLL("wevtapi.dll")
	evtQuery  = wevtapi.NewProc("EvtQuery")
	evtNext   = wevtapi.NewProc("EvtNext")
	evtRender = wevtapi.NewProc("EvtRender")
	evtClose  = wevtapi.NewProc("EvtClose")
)

const (
	evtChannelPath      = 0x1
	evtForwardDirection = 0x100
	evtReverseDirection = 0x200
	evtRenderEventXML   = 1

	errorInsufficientBuffer syscall.Errno = 122
	errorNoMoreItems        syscall.Errno = 259
	errorChannelNotFound    syscall.Errno = 15007
)

// windowsJournal reads the logs of Windows. It writes nothing, and runs no program.
func windowsJournal() journal {
	computer, _ := os.Hostname()
	names := windowsNames{computer: computer, account: func(text string) (string, string) {
		sid, err := syscall.StringToSid(text)
		if err != nil {
			return "", ""
		}
		name, domain, _, err := sid.LookupAccount("")
		if err != nil {
			return "", ""
		}
		return domain, name
	}}
	log := func(name, channel string) numbered {
		// One entry, whatever it is, from an end of the log.
		end := func(ctx context.Context, direction uintptr) (number int64, found bool, err error) {
			for text, err := range events(ctx, channel, "*", direction) {
				if err != nil {
					return 0, false, err
				}
				i, err := names.read(channel, text)
				return i.number, true, err
			}
			return 0, false, nil
		}
		return numbered{name: name,
			bounds: func(ctx context.Context) (bounds, error) {
				first, found, err := end(ctx, evtForwardDirection)
				if errors.Is(err, errorChannelNotFound) {
					return bounds{}, nil
				}
				if err != nil || !found {
					return bounds{state: empty}, err
				}
				last, found, err := end(ctx, evtReverseDirection)
				if err != nil || !found {
					return bounds{state: empty}, err
				}
				return bounds{from: first - 1, last: last, state: holds}, nil
			},
			after: func(ctx context.Context, number int64) iter.Seq2[item, error] {
				return func(yield func(item, error) bool) {
					for text, err := range events(ctx, "", eventQuery(channel, number), evtForwardDirection) {
						var i item
						if err == nil {
							i, err = names.read(channel, text)
						}
						if !yield(i, err) || err != nil {
							return
						}
					}
				}
			}}
	}
	return merged(hostNow, hostSettle, log("security", securityLog), log("ssh", sshLog))
}

// events gives what a query finds in the logs, each entry as XML.
func events(ctx context.Context, channel, query string, direction uintptr) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		var path *uint16
		if channel != "" {
			path, _ = syscall.UTF16PtrFromString(channel)
		}
		text, err := syscall.UTF16PtrFromString(query)
		if err != nil {
			yield(nil, err)
			return
		}
		found, _, err := evtQuery.Call(0, uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(text)), evtChannelPath|direction)
		if found == 0 {
			yield(nil, err)
			return
		}
		defer evtClose.Call(found)
		var handles [64]uintptr
		buffer := make([]uint16, 8<<10)
		for ctx.Err() == nil {
			var n uint32
			if ok, _, err := evtNext.Call(found, uintptr(len(handles)), uintptr(unsafe.Pointer(&handles[0])), 10000, 0, uintptr(unsafe.Pointer(&n))); ok == 0 {
				if !errors.Is(err, errorNoMoreItems) {
					yield(nil, err)
				}
				return
			}
			more := true
			for _, h := range handles[:n] {
				if more {
					var one []byte
					one, err = render(h, &buffer)
					more = yield(one, err) && err == nil
				}
				_, _, _ = evtClose.Call(h)
			}
			if !more {
				return
			}
		}
		yield(nil, ctx.Err())
	}
}

func render(event uintptr, buffer *[]uint16) ([]byte, error) {
	for {
		var used, properties uint32
		b := *buffer
		ok, _, err := evtRender.Call(0, event, evtRenderEventXML, uintptr(len(b)*2), uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&properties)))
		if ok != 0 {
			return []byte(syscall.UTF16ToString(b[:min(int(used/2), len(b))])), nil
		}
		if !errors.Is(err, errorInsufficientBuffer) || int(used) <= len(b)*2 {
			return nil, fmt.Errorf("an entry cannot be read: %w", err)
		}
		*buffer = make([]uint16, used/2+1)
	}
}
