package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"personal-ai-assistant/internal/usecase"
)

// Waiter нужен speech-режиму: дождаться, пока политика договорит очередь.
type Waiter interface {
	WaitIdle(ctx context.Context) error
}

// Controller — CLI-адаптер: запускает проигрывание и печатает статистику.
// Он не знает, откуда берутся данные и куда пишется лог.
type Controller struct {
	replay *usecase.Replay
	out    io.Writer
	waiter Waiter
}

func New(replay *usecase.Replay, out io.Writer, waiter Waiter) *Controller {
	return &Controller{replay: replay, out: out, waiter: waiter}
}

func (c *Controller) Run(ctx context.Context, shiftID, limit int) error {
	stats, err := c.replay.Run(ctx, shiftID, limit)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(
		c.out,
		"shift=%d snapshots=%d notifications=%d exposures=%d recommended=%d skipped=%d filtered=%d outliers=%d missing_orders=%d\n",
		shiftID,
		stats.Snapshots,
		stats.Notifications,
		stats.Exposures,
		stats.Recommended,
		stats.Skipped,
		stats.Filtered,
		stats.Outliers,
		stats.Missing,
	); err != nil {
		return err
	}

	if c.waiter != nil {
		waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := c.waiter.WaitIdle(waitCtx); err != nil {
			return fmt.Errorf("wait for speech: %w", err)
		}
		if withErr, ok := c.waiter.(interface{ Err() error }); ok {
			if err := withErr.Err(); err != nil {
				return fmt.Errorf("speech: %w", err)
			}
		}
	}
	return nil
}
