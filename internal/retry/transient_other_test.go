//go:build !windows

package retry

import (
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"
)

func TestRunDoesNotRetryOnNonWindows(t *testing.T) {
	target := syscall.Errno(32)
	calls := 0
	err := Run(func() error {
		calls++
		return target
	}, time.Millisecond, time.Second)
	if err != target {
		t.Fatalf("Run returned %v, want %v", err, target)
	}
	if calls != 1 {
		t.Fatalf("operation called %d times, want 1", calls)
	}
}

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
