package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/report"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/trigger"
)

// triggerInterval fires trig every d until ctx ends, logging failures a running scan is not.
func triggerInterval(ctx context.Context, d time.Duration, trig trigger.Trigger) {
	report.Every(ctx, d, func() {
		if err := trig.Trigger(ctx); err != nil && !errors.Is(err, trigger.ErrAlreadyRunning) {
			slog.Warn("scheduled scan trigger failed", "error", err)
		}
	})
}
