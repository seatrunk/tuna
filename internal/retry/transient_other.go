//go:build !windows

package retry

func isTransient(error) bool {
	return false
}
