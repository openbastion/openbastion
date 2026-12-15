package domain

// BrowserSFTPPolicy controls browser-initiated SFTP independently by direction.
// Both directions are disabled for every account until an administrator opts in.
type BrowserSFTPPolicy struct {
	UploadEnabled   bool `json:"uploadEnabled"`
	DownloadEnabled bool `json:"downloadEnabled"`
}
