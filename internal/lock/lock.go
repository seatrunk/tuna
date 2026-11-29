package lock

import (
	"errors"
	"fmt"
	"os"
	"time"
)

var ErrTimeout = errors.New("timed out acquiring lock")

type Lock struct {
	file *os.File
}

func Acquire(lockPath string) (*Lock, error) {
	return acquire(lockPath, 10*time.Millisecond, 2*time.Second)
}

func acquire(lockPath string, interval, timeout time.Duration) (*Lock, error) {
	return acquireWithDebug(lockPath, interval, timeout, func(f *os.File) error { return writeDebug(f) })
}

func acquireWithDebug(lockPath string, interval, timeout time.Duration, debug func(*os.File) error) (*Lock, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	locked := false
	defer func() {
		if !locked {
			f.Close()
		}
	}()
	deadline := time.Now().Add(timeout)
	for {
		ok, err := tryLock(f)
		if err != nil {
			return nil, fmt.Errorf("lock %q: %w", lockPath, err)
		}
		if ok {
			break
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("lock %q: %w", lockPath, ErrTimeout)
		}
		time.Sleep(min(interval, remaining))
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("lock %q: %w", lockPath, ErrTimeout)
		}
	}
	_ = debug(f)
	locked = true
	return &Lock{file: f}, nil
}

func (l *Lock) Close() error {
	return l.file.Close()
}

type debugFile interface {
	Truncate(int64) error
	Write([]byte) (int, error)
}

func writeDebug(f debugFile) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err := fmt.Fprintf(f, "pid=%d timestamp=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
