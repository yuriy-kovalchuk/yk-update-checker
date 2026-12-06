package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/trigger"
)

type intervalTrigger struct{ err error }

func (t intervalTrigger) Trigger(context.Context) error { return t.err }
func (t intervalTrigger) Available() bool               { return true }
func (t intervalTrigger) Running(context.Context) bool  { return false }

// TestTriggerIntervalLogsFailures: a scheduled scan that cannot start must not fail silently; "already running" is the one business-as-usual failure.
func TestTriggerIntervalLogsFailures(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		wantLog bool
	}{
		{"a spawn failure", errors.New("fork/exec: no such file"), true},
		{"a running scan", trigger.ErrAlreadyRunning, false},
		{"a triggered scan", nil, false},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Every runs its function once, then sees the cancelled context and returns
		triggerInterval(ctx, time.Hour, intervalTrigger{err: tc.err})
		if got := strings.Contains(buf.String(), "trigger failed"); got != tc.wantLog {
			t.Errorf("%s: logged=%v, want=%v (%q)", tc.name, got, tc.wantLog, buf.String())
		}
	}
}
