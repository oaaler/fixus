package controller

import "testing"

// A line that changes only in its numbers is the same problem.
func TestFingerprint(t *testing.T) {
	if fingerprint("Media / Arr health: 3 problems, 120 ms") != fingerprint("Media / Arr health: 7 problems, 95 ms") {
		t.Error("other numbers made it look new")
	}
	if fingerprint("Media / Arr health: connection refused") == fingerprint("Media / Arr health: timeout") {
		t.Error("another message looked the same")
	}
}
