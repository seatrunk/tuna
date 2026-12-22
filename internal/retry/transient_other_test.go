//go:build !windows

package retry

import (
	"errors"
	"fmt"
	"syscall"
	"testing"
)

func TestIsTransientNonWindows(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "nil error",
			err:  nil,
		},
		{
			name: "generic error",
			err:  errors.New("boom"),
		},
		{
			name: "wrapped error",
			err:  fmt.Errorf("open: %w", errors.New("boom")),
		},
		{
			name: "errno five",
			err:  syscall.Errno(5),
		},
		{
			name: "errno thirty two",
			err:  syscall.Errno(32),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if isTransient(tc.err) {
				t.Fatalf("isTransient(%v) = true, want false", tc.err)
			}
		})
	}
}
