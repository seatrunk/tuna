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
			err:  syscall.ERROR_ACCESS_DENIED,
			want: true,
		},
		{
			name: "sharing violation",
			err:  syscall.ERROR_SHARING_VIOLATION,
			want: true,
		},
		{
			name: "wrapped access denied",
			err:  &os.PathError{Op: "open", Path: "tasks.json", Err: syscall.ERROR_ACCESS_DENIED},
			want: true,
		},
		{
			name: "wrapped sharing violation",
			err:  fmt.Errorf("rename: %w", syscall.ERROR_SHARING_VIOLATION),
			want: true,
		},
		{
			name: "other errno",
			err:  syscall.ERROR_FILE_NOT_FOUND,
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
