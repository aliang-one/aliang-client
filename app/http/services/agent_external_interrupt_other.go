//go:build !unix && !windows

package services

// defaultExternalInterruptTargetMatches has no cheap identity probe on this
// platform; permissive-by-default keeps the guard from degrading the feature.
func defaultExternalInterruptTargetMatches(pid int) bool {
	return true
}
