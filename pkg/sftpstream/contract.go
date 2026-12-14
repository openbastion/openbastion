// Package sftpstream defines the bounded WebSocket transport shared by the
// User Portal, API Gateway and SSH Proxy for browser SFTP (ADR-0202).
package sftpstream

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

const (
	// BrowserSubprotocol is negotiated between the browser and API Gateway.
	BrowserSubprotocol = "openbastion.sftp.v1"
	// ProxySubprotocol is negotiated only between the API Gateway and SSH Proxy.
	ProxySubprotocol = "openbastion.ssh-sftp.v1"

	// MaxFrameBytes bounds each binary WebSocket frame. SFTP packets may span
	// several frames; the SFTP parser applies its own packet-size limit.
	MaxFrameBytes = 64 << 10
	// MaxControlBytes bounds the initial JSON attach/ready handshake only.
	MaxControlBytes = 256

	HandshakeTimeoutSeconds  = 5
	ProxyReadyTimeoutSeconds = 5

	DefaultMaxBytesPerSecond int64 = 1 << 20
	MinMaxBytesPerSecond     int64 = 1 << 16
	MaxMaxBytesPerSecond     int64 = 10 << 30

	MaxFileBytes             int64 = 100 << 20
	MaxDirectoryEntries            = 1000
	MaxOpenHandles                 = 4
	MaxPendingReads                = 16
	MaxPendingDirectoryReads       = 4
	MaxTransferDuration            = 15 * time.Minute
	MaxSessionDuration             = 30 * time.Minute
)

var (
	ErrFrameTooLarge    = errors.New("sftpstream: frame too large")
	ErrUnsupportedFrame = errors.New("sftpstream: unsupported frame")
)

// ValidateBinaryFrame rejects empty and oversized frames before they enter the
// proxy relay. SFTP protocol packets are reassembled by the stream adapter.
func ValidateBinaryFrame(data []byte) error {
	if len(data) == 0 {
		return ErrUnsupportedFrame
	}
	if len(data) > MaxFrameBytes {
		return ErrFrameTooLarge
	}
	return nil
}

// ParseMaxBytesPerSecond parses SSH_WEB_SFTP_MAX_BYTES_PER_SECOND. An absent
// value selects the bounded default; malformed, zero and out-of-range values
// are startup errors rather than an accidental unlimited transfer rate.
func ParseMaxBytesPerSecond(raw string) (int64, error) {
	if raw == "" {
		return DefaultMaxBytesPerSecond, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < MinMaxBytesPerSecond || n > MaxMaxBytesPerSecond {
		return 0, fmt.Errorf("SSH_WEB_SFTP_MAX_BYTES_PER_SECOND must be an integer from %d to %d bytes/s", MinMaxBytesPerSecond, MaxMaxBytesPerSecond)
	}
	return n, nil
}
