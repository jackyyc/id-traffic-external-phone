package main

import (
	"context"
	"id6x/traffic/internal/arhud"
	"log"
	"sync/atomic"
	"time"
)

func hudFrame(v view, now time.Time) arhud.Frame {
	if v.index < 0 || v.lease <= 0 {
		return arhud.Frame{Index: -1}
	}
	return arhud.Frame{Index: v.index, ValidUntil: now.Add(v.lease)}
}
func runHUD(ctx context.Context, target string, streams phoneStreams, out *atomic.Value) {
	if err := arhud.Run(ctx, arhud.Config{TargetFile: target, Notify: func(s arhud.Status) { out.Store(s) }}, func(now time.Time) arhud.Frame { return hudFrame(streams.current(now), now) }); err != nil {
		log.Printf("optional HUD output stopped: %v", err)
	}
}
