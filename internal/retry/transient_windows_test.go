//go:build windows

package retry

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
)

func TestIsTransientWindows(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "access denied",
			err:  errorAccessDenied,
			want: true,
		},
		{
			name: "sharing violation",
			err:  errorSharingViolation,
			want: true,
		},
		{
			name: "wrapped access denied",
			err:  &os.PathError{Op: "open", Path: "tasks.json", Err: errorAccessDenied},
			want: true,
		},
		{
			name: "wrapped sharing violation",
			err:  fmt.Errorf("rename: %w", errorSharingViolation),
			want: true,
		},
		{
			name: "other errno",
			err:  syscall.Errno(2),
			want: false,
		},
		{
			name: "other error",
			err:  errors.New("boom"),
			want: false,
		},
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransient(tc.err); got != tc.want {
				t.Fatalf("isTransient(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
