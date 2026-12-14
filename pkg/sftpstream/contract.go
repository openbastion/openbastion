// Package sftpstream defines the bounded WebSocket transport shared by the
// User Portal, API Gateway and SSH Proxy for browser SFTP (ADR-0202).
package sftpstream

import "errors"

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
