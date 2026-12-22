package retry

import (
	"errors"
	"testing"
	"time"
)

type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Sleep(duration time.Duration) {
	c.sleeps = append(c.sleeps, duration)
	c.now = c.now.Add(duration)
}

func testTransient(err error) bool {
	return errors.Is(err, errTransient)
}

var errTransient = errors.New("transient error")

func TestRetriesTransientFailuresUntilSuccess(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	calls := 0
	operation := func() error {
		calls++
		if calls <= 3 {
			return errTransient
		}
		return nil
	}
	err := run(operation, 10*time.Millisecond, time.Second, clock.Now, clock.Sleep, testTransient)
	if err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
	if calls != 4 {
		t.Fatalf("operation called %d times, want 4", calls)
	}
	if len(clock.sleeps) != 3 {
		t.Fatalf("sleep called %d times, want 3", len(clock.sleeps))
	}
	for _, duration := range clock.sleeps {
		if duration != 10*time.Millisecond {
			t.Fatalf("sleep duration = %v, want 10ms", duration)
		}
	}
}

func TestDeadlineExhaustedReturnsLastTransientError(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	calls := 0
	var last error
	operation := func() error {
		calls++
		last = &attemptError{attempt: calls}
		return last
	}
	transient := func(error) bool { return true }
	err := run(operation, 10*time.Millisecond, 50*time.Millisecond, clock.Now, clock.Sleep, transient)
	if err != last {
		t.Fatalf("run returned %v, want last error %v", err, last)
	}
	if calls != 6 {
		t.Fatalf("operation called %d times, want 6", calls)
	}
	if len(clock.sleeps) != 5 {
		t.Fatalf("sleep called %d times, want 5", len(clock.sleeps))
	}
}

type attemptError struct {
	attempt int
}

func (e *attemptError) Error() string {
	return "transient attempt"
}

func TestDeadlineClampsFinalWait(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	calls := 0
	err := run(func() error {
		calls++
		return errTransient
	}, 10*time.Millisecond, 25*time.Millisecond, clock.Now, clock.Sleep, testTransient)
	if !errors.Is(err, errTransient) {
		t.Fatalf("run returned %v, want %v", err, errTransient)
	}
	if calls != 4 {
		t.Fatalf("operation called %d times, want 4", calls)
	}
	want := []time.Duration{10 * time.Millisecond, 10 * time.Millisecond, 5 * time.Millisecond}
	if len(clock.sleeps) != len(want) {
		t.Fatalf("sleep calls = %v, want %v", clock.sleeps, want)
	}
	for i, duration := range want {
		if clock.sleeps[i] != duration {
			t.Fatalf("sleep calls = %v, want %v", clock.sleeps, want)
		}
	}
}

func TestNonTransientErrorFailsImmediately(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	boom := errors.New("boom")
	calls := 0
	err := run(func() error {
		calls++
		return boom
	}, 10*time.Millisecond, time.Second, clock.Now, clock.Sleep, testTransient)
	if err != boom {
		t.Fatalf("run returned %v, want %v", err, boom)
	}
	if calls != 1 {
		t.Fatalf("operation called %d times, want 1", calls)
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("sleep called %v, want none", clock.sleeps)
	}
}

func TestZeroIntervalUsesDefaultInterval(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	calls := 0
	err := run(func() error {
		calls++
		if calls == 1 {
			return errTransient
		}
		return nil
	}, 0, time.Second, clock.Now, clock.Sleep, testTransient)
	if err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
	if calls != 2 {
		t.Fatalf("operation called %d times, want 2", calls)
	}
	if len(clock.sleeps) != 1 {
		t.Fatalf("sleep called %d times, want 1", len(clock.sleeps))
	}
	if clock.sleeps[0] != DefaultInterval {
		t.Fatalf("sleep duration = %v, want %v", clock.sleeps[0], DefaultInterval)
	}
}

func TestZeroFailuresCallsOnceWithoutWaiting(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	calls := 0
	err := run(func() error {
		calls++
		return nil
	}, 10*time.Millisecond, time.Second, clock.Now, clock.Sleep, testTransient)
	if err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
	if calls != 1 {
		t.Fatalf("operation called %d times, want 1", calls)
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("sleep called %v, want none", clock.sleeps)
	}
}

func TestZeroTimeoutAttemptsOnce(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	calls := 0
	var last error
	err := run(func() error {
		calls++
		last = errTransient
		return last
	}, 10*time.Millisecond, 0, clock.Now, clock.Sleep, testTransient)
	if err != errTransient {
		t.Fatalf("run returned %v, want %v", err, errTransient)
	}
	if calls != 1 {
		t.Fatalf("operation called %d times, want 1", calls)
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("sleep called %v, want none", clock.sleeps)
	}
}

func TestDefaults(t *testing.T) {
	if DefaultInterval != 10*time.Millisecond {
		t.Fatalf("DefaultInterval = %v, want 10ms", DefaultInterval)
	}
	if DefaultTimeout != time.Second {
		t.Fatalf("DefaultTimeout = %v, want 1s", DefaultTimeout)
	}
}

func TestDoReturnsNilOnSuccess(t *testing.T) {
	calls := 0
	err := Do(func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("Do returned %v, want nil", err)
	}
	if calls != 1 {
		t.Fatalf("operation called %d times, want 1", calls)
	}
}
