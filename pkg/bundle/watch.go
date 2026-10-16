package bundle

import (
	"context"
	"fmt"
	"time"
)

// WatchOptions configures the bundle watch loop.
type WatchOptions struct {
	Repo     string
	Interval time.Duration
	// InitialVersion is the tag recorded in the version file at start-up (0
	// when there is none). When it is at or ahead of the latest published tag
	// the initial pull is skipped, so restarting watch on an already-current
	// appliance does not re-unbundle.
	InitialVersion int
	// Pull executes a full pull (including the version file update) and
	// returns the tag that was pulled.
	Pull func(ctx context.Context) (int, error)
	// Sleep blocks for the poll interval; it is injectable for tests. When
	// nil, a context-aware time.Sleep is used.
	Sleep func(ctx context.Context, d time.Duration) error
	Logf  Logf
}

// Watch performs an initial pull unless the recorded version
// (WatchOptions.InitialVersion) is already at or ahead of the latest tag,
// then polls the repository every Interval and pulls when a newer integer tag
// appears. An initial-pull failure is logged, not fatal; individual pull
// failures are logged and retried on the next interval. It only returns when
// ctx is done or a fatal error (e.g. missing tooling) occurs.
func Watch(ctx context.Context, opts *WatchOptions) error {
	log := opts.Logf
	if log == nil {
		log = func(string, ...any) {}
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}

	current := opts.InitialVersion

	// Skip the initial pull when the recorded version is already at or ahead
	// of the latest published tag. If the latest tag cannot be determined (or
	// no version is recorded), fall through and perform the initial pull as
	// before (its failure is still non-fatal and retried on the next interval).
	doInitialPull := true
	if current > 0 {
		if latest, err := LatestTag(ctx, opts.Repo); err == nil && current >= latest {
			log(">> Already up to date (tag %d), skipping initial pull", current)
			doInitialPull = false
		}
	}
	if doInitialPull {
		if tag, err := opts.Pull(ctx); err != nil {
			log(">> Initial pull failed: %v (will retry)", err)
		} else {
			current = tag
			log(">> Initial pull complete (tag %d)", tag)
		}
	}

	for {
		if err := sleep(ctx, opts.Interval); err != nil {
			return err
		}
		log(">> Checking for updates...")
		latest, err := LatestTag(ctx, opts.Repo)
		if err != nil {
			return fmt.Errorf("failed to list tags: %w", err)
		}
		if latest > current {
			log(">> New version available (%d > %d), pulling", latest, current)
			tag, err := opts.Pull(ctx)
			if err != nil {
				log(">> Pull failed: %v (will retry)", err)
				continue
			}
			current = tag
			log(">> Pull complete (tag %d)", tag)
		} else {
			log(">> No updates (latest %d), sleeping for %s", latest, opts.Interval)
		}
	}
}
