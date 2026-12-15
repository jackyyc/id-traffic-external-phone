package main

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"time"
)

const (
	redVoiceWindowStart = 7 * time.Second
	redVoiceWindowEnd   = 5 * time.Second
	redVoiceTimeout     = 5 * time.Second
)

type redVoice struct {
	file        string
	device      string
	finished    chan struct{}
	nextAttempt time.Time
}

func (s *state) inRedVoiceWindow(now time.Time) bool {
	remaining := s.endsAt.Sub(now)
	return !s.testing && s.light == redLight &&
		now.Before(s.validUntil) && now.Before(s.lastMessage.Add(linkTTL)) &&
		remaining > redVoiceWindowEnd && remaining <= redVoiceWindowStart
}

func (s *state) takeRedVoice(now time.Time) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.redPrompted || !s.inRedVoiceWindow(now) {
		return 0, false
	}
	s.redPrompted = true
	return s.redPhase, true
}

func redVoiceCurrent(streams phoneStreams, stream *state, phase uint64, now time.Time) bool {
	active, _ := streams.active(now)
	if active != stream {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.redPhase == phase && stream.inRedVoiceWindow(now)
}

func redVoiceAllowed(known bool, speed float64) bool {
	return !known || speed <= 1
}

func (p *redVoice) poll(ctx context.Context, streams phoneStreams, now time.Time) {
	if p == nil || now.Before(p.nextAttempt) {
		return
	}
	if p.finished != nil {
		select {
		case <-p.finished:
		default:
			return
		}
	}
	stream, _ := streams.active(now)
	if stream == nil {
		return
	}
	phase, ok := stream.takeRedVoice(now)
	if !ok {
		return
	}

	done := make(chan struct{})
	p.finished = done
	p.nextAttempt = now.Add(redVoiceTimeout)
	go func() {
		defer close(done)
		if ctx.Err() != nil || !redVoiceCurrent(streams, stream, phase, time.Now()) {
			return
		}
		speed, known := readDisplaySpeed(ctx)
		if redVoiceAllowed(known, speed) && ctx.Err() == nil &&
			redVoiceCurrent(streams, stream, phase, time.Now()) {
			p.play(ctx)
		}
	}()
}

func (p *redVoice) wait() {
	if p != nil && p.finished != nil {
		<-p.finished
	}
}

func (p *redVoice) play(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, redVoiceTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/gst-launch-1.0", "-q",
		"filesrc", "location="+p.file, "!", "wavparse", "!", "alsasink", "device="+p.device)
	boundCommand(cmd)
	cmd.WaitDelay = 300 * time.Millisecond
	var stderr cappedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil && ctx.Err() != context.Canceled {
		detail := strings.Join(strings.Fields(stderr.String()), " ")
		if len(detail) > 240 {
			detail = detail[:240]
		}
		log.Printf("traffic-light voice failed: %v %s", err, detail)
	}
}
