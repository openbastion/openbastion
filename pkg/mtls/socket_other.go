//go:build !unix

package mtls

import (
	"errors"
	"net"
)

func listenSocket(string) (net.Listener, error) {
	return nil, errors.New("listening on a Unix socket is not supported on this system")
}
