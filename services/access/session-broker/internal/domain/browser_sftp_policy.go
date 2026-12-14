package domain

import "errors"

// BrowserSFTPPolicy is the account's independently granted browser transfer directions.
// A zero value denies both directions.
type BrowserSFTPPolicy struct {
	UploadEnabled   bool `json:"uploadEnabled"`
	DownloadEnabled bool `json:"downloadEnabled"`
}

// ErrBrowserSFTPDisabled is returned when the account has not enabled either browser transfer direction.
var ErrBrowserSFTPDisabled = errors.New("browser SFTP is not enabled for this account")
