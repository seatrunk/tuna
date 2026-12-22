package retry

import "time"

const (
	DefaultInterval = 10 * time.Millisecond
	DefaultTimeout  = time.Second
)

func Do(operation func() error) error {
	return Run(operation, DefaultInterval, DefaultTimeout)
}

func Run(operation func() error, interval, timeout time.Duration) error {
	return run(operation, interval, timeout, time.Now, time.Sleep, isTransient)
}

func run(operation func() error, interval, timeout time.Duration, now func() time.Time, sleep func(time.Duration), transient func(error) bool) error {
	if interval <= 0 {
		interval = DefaultInterval
	}
	deadline := now().Add(timeout)
	for {
		err := operation()
		if err == nil || !transient(err) {
			return err
		}
		remaining := deadline.Sub(now())
		if remaining <= 0 {
			return err
		}
		sleep(min(interval, remaining))
		if !now().Before(deadline) {
			return err
		}
	}
}
