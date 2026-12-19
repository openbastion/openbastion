package engine

import "testing"

// TestRDPWindows_Ready is a workflow barrier: wait for the per-run pinned certificate and
// rdp-ready.txt before protocol-isolation tests open their first connection. The isolation
// package deliberately runs before the broad interoperability suite, so it cannot rely on
// windowsTarget's readiness wait inside that later suite.
func TestRDPWindows_Ready(t *testing.T) {
	_ = windowsTarget(t)
}
