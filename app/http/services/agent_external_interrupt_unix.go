//go:build unix

package services

import (
	"os/exec"
	"strconv"
	"strings"
)

// defaultExternalInterruptTargetMatches is the pid-reuse guard: Claude Code
// prunes dead pid records "not always promptly", so a stale record can name a
// recycled pid. Verify the process command line mentions "claude" before
// injecting an Esc key into its terminal (the TUI binary and its SDK
// entrypoints all carry the name).
// `ps` failure is deliberately permissive (returns true) — a flaky probe must
// never degrade the feature; it only exists to catch obvious mismatches.
func defaultExternalInterruptTargetMatches(pid int) bool {
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return true
	}
	return strings.Contains(strings.ToLower(string(out)), "claude")
}
