//go:build !unix

package engine

// allocatedBytes: unknown outside Unix (the Windows target runs on Linux runners only).
func allocatedBytes(string) int64 { return -1 }
