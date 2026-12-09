package adapters

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// Adapter is an inbound interface of the server (HTTP, MQTT, ...).
type Adapter interface {
	// Name identifies the adapter in log output.
	Name() string
	// Start blocks until ctx is done (returns nil after a graceful shutdown)
	// or the adapter fails (returns the error). Start must be callable again
	// after it returned, so that a failed adapter can be restarted.
	Start(ctx context.Context) error
}

// restartPolicy controls how long the supervisor waits before restarting a
// failed adapter.
type restartPolicy struct {
	initialBackoff time.Duration
	maxBackoff     time.Duration
	// stableAfter resets the backoff once an adapter ran this long without failing.
	stableAfter time.Duration
}

var defaultRestartPolicy = restartPolicy{
	initialBackoff: time.Second,
	maxBackoff:     30 * time.Second,
	stableAfter:    time.Minute,
}

// RunAll starts every adapter in its own goroutine and blocks until ctx is
// done and all adapters have shut down. A failing adapter does not stop the
// others: its error is logged and the adapter is restarted with backoff.
func RunAll(ctx context.Context, logger *slog.Logger, as ...Adapter) {
	runAll(ctx, orDiscard(logger), defaultRestartPolicy, as...)
}

func runAll(ctx context.Context, logger *slog.Logger, p restartPolicy, as ...Adapter) {
	var wg sync.WaitGroup
	for _, a := range as {
		wg.Go(func() { supervise(ctx, logger, p, a) })
	}
	wg.Wait()
}

// supervise runs a until ctx is done and restarts it whenever it fails.
func supervise(ctx context.Context, logger *slog.Logger, p restartPolicy, a Adapter) {
	backoff := p.initialBackoff
	for {
		logger.Info("adapter starting", "adapter", a.Name())
		started := time.Now()
		err := startSafely(ctx, a)

		if ctx.Err() != nil {
			if err != nil {
				logger.Error("adapter shutdown failed", "adapter", a.Name(), "err", err)
			} else {
				logger.Info("adapter stopped", "adapter", a.Name())
			}
			return
		}
		if err == nil {
			err = fmt.Errorf("adapter returned without error before shutdown")
		}

		if time.Since(started) >= p.stableAfter {
			backoff = p.initialBackoff
		}
		logger.Error("adapter failed, restarting",
			"adapter", a.Name(),
			"err", err,
			"retry_in", backoff,
		)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, p.maxBackoff)
	}
}

// startSafely calls a.Start and turns a panic into an error, so that a bug
// in one adapter cannot crash the whole server.
func startSafely(ctx context.Context, a Adapter) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return a.Start(ctx)
}
