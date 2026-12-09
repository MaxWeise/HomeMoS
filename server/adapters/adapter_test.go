package adapters

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Unit tests for the adapter supervisor and the Start/stop lifecycle of the
// concrete adapters.

var fastRestart = restartPolicy{
	initialBackoff: time.Millisecond,
	maxBackoff:     5 * time.Millisecond,
	stableAfter:    time.Minute,
}

// fakeAdapter runs the given behaviour for each call of Start.
type fakeAdapter struct {
	name  string
	calls atomic.Int32
	run   func(ctx context.Context, call int32) error
}

func (f *fakeAdapter) Name() string { return f.name }

func (f *fakeAdapter) Start(ctx context.Context) error {
	return f.run(ctx, f.calls.Add(1))
}

// blockUntilDone is a healthy adapter: it runs until ctx is done.
func blockUntilDone(ctx context.Context, _ int32) error {
	<-ctx.Done()
	return nil
}

// syncBuffer is a goroutine-safe log sink.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runInBackground starts runAll and returns a function that cancels ctx and
// waits for runAll to return, failing the test if it hangs.
func runInBackground(t *testing.T, logs *syncBuffer, as ...Adapter) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	logger := slog.New(slog.NewTextHandler(logs, nil))

	done := make(chan struct{})
	go func() {
		runAll(ctx, logger, fastRestart, as...)
		close(done)
	}()

	return func() {
		t.Helper()
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("runAll did not return after ctx was cancelled")
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRunAll_RestartsFailingAdapterAndLogsError(t *testing.T) {
	failing := &fakeAdapter{name: "flaky", run: func(ctx context.Context, call int32) error {
		if call < 3 {
			return errors.New("boom")
		}
		return blockUntilDone(ctx, call)
	}}
	healthy := &fakeAdapter{name: "healthy", run: blockUntilDone}

	var logs syncBuffer
	stop := runInBackground(t, &logs, failing, healthy)
	waitFor(t, func() bool { return failing.calls.Load() >= 3 })
	stop()

	if got := failing.calls.Load(); got != 3 {
		t.Errorf("flaky adapter started %d times, want 3", got)
	}
	if got := healthy.calls.Load(); got != 1 {
		t.Errorf("healthy adapter started %d times, want 1 (must not be affected)", got)
	}
	out := logs.String()
	if n := strings.Count(out, "adapter failed, restarting"); n != 2 {
		t.Errorf("logged %d restarts, want 2; logs:\n%s", n, out)
	}
	if !strings.Contains(out, "adapter=flaky") || !strings.Contains(out, "err=boom") {
		t.Errorf("error log lacks adapter name or error; logs:\n%s", out)
	}
}

func TestRunAll_RecoversPanic(t *testing.T) {
	panicking := &fakeAdapter{name: "panicky", run: func(ctx context.Context, call int32) error {
		if call == 1 {
			panic("kaputt")
		}
		return blockUntilDone(ctx, call)
	}}

	var logs syncBuffer
	stop := runInBackground(t, &logs, panicking)
	waitFor(t, func() bool { return panicking.calls.Load() >= 2 })
	stop()

	if !strings.Contains(logs.String(), "panic: kaputt") {
		t.Errorf("panic not logged; logs:\n%s", logs.String())
	}
}

func TestRunAll_ReturnsOnCancel(t *testing.T) {
	a := &fakeAdapter{name: "a", run: blockUntilDone}
	b := &fakeAdapter{name: "b", run: blockUntilDone}

	var logs syncBuffer
	stop := runInBackground(t, &logs, a, b)
	waitFor(t, func() bool { return a.calls.Load() == 1 && b.calls.Load() == 1 })
	stop()

	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("clean shutdown logged an error; logs:\n%s", logs.String())
	}
}

// startAndCancel starts a, cancels ctx shortly after and returns Start's result.
func startAndCancel(t *testing.T, a Adapter) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- a.Start(ctx) }()

	time.Sleep(50 * time.Millisecond) // let the listener come up
	cancel()

	select {
	case err := <-errCh:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after ctx was cancelled")
		return nil
	}
}

func TestWebAdapter_StartStopsOnCancel(t *testing.T) {
	w, err := NewWebAdapter("127.0.0.1:0", &fakeMeasurements{})
	if err != nil {
		t.Fatalf("NewWebAdapter: %v", err)
	}
	for i := range 2 { // second run checks that Start can be called again
		if err := startAndCancel(t, w); err != nil {
			t.Fatalf("run %d: Start returned %v, want nil", i+1, err)
		}
	}
}

func TestMQTTAdapter_StartStopsOnCancel(t *testing.T) {
	m, err := NewMQTTAdapter("127.0.0.1:0")
	if err != nil {
		t.Fatalf("NewMQTTAdapter: %v", err)
	}
	for i := range 2 {
		if err := startAndCancel(t, m); err != nil {
			t.Fatalf("run %d: Start returned %v, want nil", i+1, err)
		}
	}
}

func TestNewMQTTAdapter_RejectsEmptyAddr(t *testing.T) {
	if _, err := NewMQTTAdapter(""); err == nil {
		t.Fatal("want error for empty addr")
	}
}

func TestWebAdapter_StartFailsOnBusyPort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()

	w, err := NewWebAdapter(l.Addr().String(), &fakeMeasurements{})
	if err != nil {
		t.Fatalf("NewWebAdapter: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := w.Start(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("Start = %v, want an immediate error for a busy port", err)
	}
}
