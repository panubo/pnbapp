package bundle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/panubo/pnbapp/internal/testutil"
)

// fakeSleep returns a Sleep func that returns immediately and cancels the
// context after the given number of calls.
func fakeSleep(
	cancel *context.CancelFunc,
	afterCalls int32,
) func(context.Context, time.Duration) error {
	var calls int32
	return func(ctx context.Context, _ time.Duration) error {
		if atomic.AddInt32(&calls, 1) >= afterCalls {
			(*cancel)()
		}
		return ctx.Err()
	}
}

// captureLogs accumulates watch log output for assertion. Reading after the
// Watch goroutine has exited (via the error channel) is safe.
type captureLogs struct {
	buf strings.Builder
}

func (c *captureLogs) Logf(format string, args ...any) {
	c.buf.WriteString(strings.TrimSpace(fmt.Sprintf(format, args...)))
	c.buf.WriteString("\n")
}

func (c *captureLogs) String() string { return c.buf.String() }

func TestWatch_PullsNewerTag(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte("5\n"), nil
	}, "repo", "tags")

	ctx, cancel := context.WithCancel(context.Background())
	var pulls int32
	logs := &captureLogs{}

	errCh := make(chan error, 1)
	go func() {
		errCh <- Watch(ctx, &WatchOptions{
			Repo:     "repo",
			Interval: time.Second,
			Pull: func(context.Context) (int, error) {
				n := atomic.AddInt32(&pulls, 1)
				// First call is the initial pull (tag 3), second the update.
				return int(n) + 2, nil
			},
			Sleep: fakeSleep(&cancel, 2),
			Logf:  logs.Logf,
		})
	}()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	// Initial pull + one update pull (5 > 3).
	if got := atomic.LoadInt32(&pulls); got != 2 {
		t.Errorf("expected 2 pulls, got %d", got)
	}
	if !strings.Contains(logs.String(), "New version available") {
		t.Errorf("expected update log, got %q", logs.String())
	}
}

// TestWatch_SkipsInitialPullWhenCurrent verifies that restarting watch on an
// appliance whose recorded version already matches the latest published tag
// does not perform an initial pull.
func TestWatch_SkipsInitialPullWhenCurrent(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte("5\n"), nil
	}, "repo", "tags")

	ctx, cancel := context.WithCancel(context.Background())
	var pulls int32
	logs := &captureLogs{}

	errCh := make(chan error, 1)
	go func() {
		errCh <- Watch(ctx, &WatchOptions{
			Repo:           "repo",
			Interval:       time.Second,
			InitialVersion: 5, // already current (latest is 5)
			Pull: func(context.Context) (int, error) {
				atomic.AddInt32(&pulls, 1)
				return 5, nil
			},
			Sleep: fakeSleep(&cancel, 2),
			Logf:  logs.Logf,
		})
	}()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got := atomic.LoadInt32(&pulls); got != 0 {
		t.Errorf("expected no pulls when already current, got %d", got)
	}
	if !strings.Contains(logs.String(), "Already up to date") {
		t.Errorf("expected up-to-date log, got %q", logs.String())
	}
}

// TestWatch_PullsWhenVersionBehind verifies that a recorded version older than
// the latest tag still triggers the initial pull.
func TestWatch_PullsWhenVersionBehind(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte("5\n"), nil
	}, "repo", "tags")

	ctx, cancel := context.WithCancel(context.Background())
	var pulls int32
	logs := &captureLogs{}

	errCh := make(chan error, 1)
	go func() {
		errCh <- Watch(ctx, &WatchOptions{
			Repo:           "repo",
			Interval:       time.Second,
			InitialVersion: 3, // behind latest (5)
			Pull: func(context.Context) (int, error) {
				atomic.AddInt32(&pulls, 1)
				return 5, nil
			},
			Sleep: fakeSleep(&cancel, 2),
			Logf:  logs.Logf,
		})
	}()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	// One initial pull (3 < 5); no further update since current becomes 5.
	if got := atomic.LoadInt32(&pulls); got != 1 {
		t.Errorf("expected 1 initial pull, got %d", got)
	}
	if !strings.Contains(logs.String(), "Initial pull complete") {
		t.Errorf("expected initial-pull log, got %q", logs.String())
	}
}

func TestWatch_NoUpdate(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte("3\n"), nil
	}, "repo", "tags")

	ctx, cancel := context.WithCancel(context.Background())
	var pulls int32
	logs := &captureLogs{}

	errCh := make(chan error, 1)
	go func() {
		errCh <- Watch(ctx, &WatchOptions{
			Repo:     "repo",
			Interval: time.Second,
			Pull: func(context.Context) (int, error) {
				atomic.AddInt32(&pulls, 1)
				return 3, nil
			},
			Sleep: fakeSleep(&cancel, 2),
			Logf:  logs.Logf,
		})
	}()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got := atomic.LoadInt32(&pulls); got != 1 {
		t.Errorf("expected only the initial pull, got %d", got)
	}
	if !strings.Contains(logs.String(), "No updates") {
		t.Errorf("expected no-update log, got %q", logs.String())
	}
}

func TestWatch_PullFailuresAreNotFatal(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return []byte("9\n"), nil
	}, "repo", "tags")

	ctx, cancel := context.WithCancel(context.Background())
	var attempts int32
	logs := &captureLogs{}

	errCh := make(chan error, 1)
	go func() {
		errCh <- Watch(ctx, &WatchOptions{
			Repo:     "repo",
			Interval: time.Second,
			Pull: func(context.Context) (int, error) {
				atomic.AddInt32(&attempts, 1)
				return 0, errors.New("pull failed")
			},
			Sleep: fakeSleep(&cancel, 2),
			Logf:  logs.Logf,
		})
	}()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled (failures must not be fatal), got %v", err)
	}
	// Initial attempt + one retried attempt in the loop; both fail and are
	// only logged.
	if got := atomic.LoadInt32(&attempts); got != 2 {
		t.Errorf("expected 2 pull attempts, got %d", got)
	}
	logsStr := logs.String()
	if !strings.Contains(logsStr, "Initial pull failed") ||
		!strings.Contains(logsStr, "Pull failed") {
		t.Errorf("expected failure logs, got %q", logsStr)
	}
}

func TestWatch_ListTagsErrorIsFatal(t *testing.T) {
	r := testutil.NewStubRunner(t)
	r.On("oras", func(...string) ([]byte, error) {
		return nil, errors.New("boom")
	}, "repo", "tags")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Watch(ctx, &WatchOptions{
			Repo:     "repo",
			Interval: time.Second,
			Pull:     func(context.Context) (int, error) { return 1, nil },
			Sleep:    fakeSleep(&cancel, 2),
		})
	}()

	err := <-errCh
	if err == nil || !strings.Contains(err.Error(), "list tags") {
		t.Errorf("expected fatal list-tags error, got %v", err)
	}
}
