package adapters

import (
	"bytes"
	"log/slog"
	"math"
	"testing"
	"time"
)

// t0 is the fixed base time for all tests. Never use time.Now() for measured_at.
var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func newBufferLogger(level slog.Level) (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})), &buf
}

func assertFloatPtr(t *testing.T, field string, want, got *float64) {
	t.Helper()
	switch {
	case want == nil && got == nil:
		return
	case want == nil:
		t.Errorf("%s: want nil, got %v", field, *got)
	case got == nil:
		t.Errorf("%s: want %v, got nil", field, *want)
	case math.Abs(*want-*got) > 1e-9:
		t.Errorf("%s: want %v, got %v", field, *want, *got)
	}
}
