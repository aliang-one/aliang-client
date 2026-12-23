//go:build windows

package services

// defaultExternalInterruptTargetMatches cannot verify process identity
// cheaply on Windows (no /proc, and Esc injection itself is unsupported
// anyway); permissive-by-default keeps the guard from degrading the feature.
func defaultExternalInterruptTargetMatches(pid int) bool {
	return true
}
