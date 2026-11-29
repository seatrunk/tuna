package lock

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLockProcess(t *testing.T) {
	mode := os.Getenv("TUNA_LOCK_TEST_MODE")
	if mode == "" {
		t.Skip("subprocess helper")
	}
	path := os.Getenv("TUNA_LOCK_TEST_PATH")
	switch mode {
	case "timeout", "spec-timeout":
		start := time.Now()
		var l *Lock
		var err error
		minimum := 100 * time.Millisecond
		if mode == "spec-timeout" {
			minimum = 2 * time.Second
			l, err = Acquire(path)
		} else {
			l, err = acquire(path, 10*time.Millisecond, minimum)
		}
		elapsed := time.Since(start)
		if l != nil {
			l.Close()
			t.Fatal("contender acquired held lock")
		}
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("got %v, want ErrTimeout", err)
		}
		if elapsed < minimum || elapsed > minimum+5*time.Second {
			t.Fatalf("timeout duration %v outside [%v, %v]", elapsed, minimum, minimum+5*time.Second)
		}
	case "read":
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(data))
		if len(fields) != 2 || fields[0] != "pid="+os.Getenv("TUNA_LOCK_TEST_PID") {
			t.Fatalf("invalid live metadata: %q", data)
		}
		if _, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(fields[1], "timestamp=")); err != nil {
			t.Fatal(err)
		}
	case "acquire", "exit", "retry", "retry-internal":
		start := time.Now()
		if strings.HasPrefix(mode, "retry") {
			fmt.Println("HELPER_READY")
		}
		var l *Lock
		var err error
		if mode == "retry-internal" {
			l, err = acquire(path, 10*time.Millisecond, 2*time.Second)
		} else {
			l, err = Acquire(path)
		}
		elapsed := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "exit" {
			fmt.Printf("HELPER_OK mode=%s\n", mode)
			os.Exit(0)
		}
		defer l.Close()
		if strings.HasPrefix(mode, "retry") && (elapsed < 100*time.Millisecond || elapsed >= 900*time.Millisecond) {
			t.Fatalf("retry duration %v outside [100ms, 900ms)", elapsed)
		}
	default:
		t.Fatalf("unknown helper mode %q", mode)
	}
	fmt.Printf("HELPER_OK mode=%s\n", mode)
}

func processCommand(ctx context.Context, path, mode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLockProcess$")
	cmd.Env = append(os.Environ(), "TUNA_LOCK_TEST_MODE="+mode, "TUNA_LOCK_TEST_PATH="+path, "TUNA_LOCK_TEST_PID="+strconv.Itoa(os.Getpid()))
	return cmd
}

func checkProcessOutput(output []byte, mode string, err error) error {
	if err != nil {
		return fmt.Errorf("helper %s: %w\n%s", mode, err, output)
	}
	for _, line := range strings.Split(string(output), "\n") {
		if line == "HELPER_OK mode="+mode {
			return nil
		}
	}
	return fmt.Errorf("helper %s missing success marker: %s", mode, output)
}

func runProcess(t *testing.T, path, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := processCommand(ctx, path, mode).CombinedOutput()
	if err := checkProcessOutput(output, mode, err); err != nil {
		t.Fatal(err)
	}
}

func TestContentionAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.lock")
	l, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	runProcess(t, path, "timeout")
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("contender modified sentinel")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("sentinel missing after Close: %v", err)
	}
	if !os.SameFile(info, afterInfo) {
		t.Fatal("sentinel replaced")
	}
	runProcess(t, path, "acquire")
}

func TestDebugMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.lock")
	if err := os.WriteFile(path, []byte(strings.Repeat("stale", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	l, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 || fields[0] != "pid="+strconv.Itoa(os.Getpid()) {
		t.Fatalf("invalid metadata: %q", data)
	}
	stamp, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(fields[1], "timestamp="))
	if err != nil || stamp.Before(start) || stamp.After(time.Now()) {
		t.Fatalf("invalid timestamp: %q (%v)", fields[1], err)
	}
}

func TestProcessExitReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.lock")
	runProcess(t, path, "exit")
	runProcess(t, path, "acquire")
}

func TestOpenError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "tasks.lock")
	l, err := Acquire(path)
	if l != nil || !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrTimeout) {
		if l != nil {
			l.Close()
		}
		t.Fatal(fmt.Sprintf("Acquire returned (%v, %v), want missing-directory error", l, err))
	}
}

func TestSpecTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.lock")
	l, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	runProcess(t, path, "spec-timeout")
}

func TestAcquireAfterWaiting(t *testing.T) {
	for _, mode := range []string{"retry", "retry-internal"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tasks.lock")
			l, err := Acquire(path)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := processCommand(ctx, path, mode)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(stdout)
			ready, readErr := reader.ReadString('\n')
			if readErr != nil || ready != "HELPER_READY\n" {
				cancel()
				cmd.Wait()
				t.Fatalf("helper not ready: %q, %v, %s", ready, readErr, stderr.String())
			}
			time.Sleep(150 * time.Millisecond)
			closeErr := l.Close()
			output, readErr := io.ReadAll(reader)
			waitErr := cmd.Wait()
			if closeErr != nil || readErr != nil {
				t.Fatalf("close: %v, read: %v", closeErr, readErr)
			}
			if err := checkProcessOutput(append(output, stderr.Bytes()...), mode, waitErr); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMetadataReadableWhileLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.lock")
	l, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	runProcess(t, path, "read")
}

func TestHelperMustRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := processCommand(ctx, filepath.Join(t.TempDir(), "tasks.lock"), "acquire")
	cmd.Args[len(cmd.Args)-1] = "-test.run=^NoSuchLockTest$"
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("unmatched test command: %v\n%s", err, output)
	}
	if err := checkProcessOutput(output, "acquire", nil); err == nil {
		t.Fatal("accepted helper that did not execute")
	}
	if err := checkProcessOutput([]byte("HELPER_OK mode=read\n"), "acquire", nil); err == nil {
		t.Fatal("accepted marker for wrong mode")
	}
}

type failingDebugFile struct {
	*os.File
	operation string
	failed    bool
}

func (f *failingDebugFile) Truncate(size int64) error {
	if f.operation == "truncate" {
		f.failed = true
		return os.ErrPermission
	}
	return f.File.Truncate(size)
}

func (f *failingDebugFile) Write(p []byte) (int, error) {
	f.failed = true
	return 0, io.ErrShortWrite
}

func TestDebugFailureKeepsLock(t *testing.T) {
	for _, operation := range []string{"truncate", "write"} {
		t.Run(operation, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tasks.lock")
			var failed bool
			l, err := acquireWithDebug(path, 10*time.Millisecond, 2*time.Second, func(f *os.File) error {
				fault := &failingDebugFile{File: f, operation: operation}
				err := writeDebug(fault)
				failed = fault.failed && err != nil
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if !failed {
				t.Fatal("debug operation did not fail")
			}
			runProcess(t, path, "timeout")
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			runProcess(t, path, "acquire")
		})
	}
}
