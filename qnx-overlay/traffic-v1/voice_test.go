package main

import (
	"testing"
	"time"
)

func TestRedVoiceWindow(t *testing.T) {
	now := time.Now()
	s := state{yellow: true}
	send := func(seq, light, seconds, age int, at time.Duration) {
		s.accept(sample(t, "1.2", firstSession, "tl", seq, light, seconds, age), phone, now.Add(at))
	}
	claim := func(at time.Time) bool {
		_, ok := s.takeRedVoice(at)
		return ok
	}
	send(1, greenLight, 7, 0, 0)
	if claim(now) {
		t.Fatal("green triggered a red-light prompt")
	}
	send(2, redLight, 9, 500, 100*time.Millisecond)
	if claim(now.Add(1400*time.Millisecond)) || !claim(now.Add(1600*time.Millisecond)) {
		t.Fatal("wrong seven-second window after capture-age correction")
	}
	send(3, redLight, 7, 0, 1700*time.Millisecond)
	if claim(now.Add(1800 * time.Millisecond)) {
		t.Fatal("duplicate red report repeated the voice")
	}
	send(4, -1, 0, 0, 2*time.Second)
	if claim(now.Add(2 * time.Second)) {
		t.Fatal("withdrawn lamp triggered a voice")
	}
	send(5, redLight, 7, 2000, 3*time.Second)
	if claim(now.Add(3 * time.Second)) {
		t.Fatal("late packet replayed the skipped window")
	}
	send(6, yellowLight, 3, 0, 10*time.Second)
	send(7, redLight, 6, 100, 11*time.Second)
	if !claim(now.Add(11 * time.Second)) {
		t.Fatal("new red phase did not permit another voice")
	}
}

func TestRedVoiceDoesNotOutliveSourceTTL(t *testing.T) {
	start := time.Now()
	s := state{yellow: true}
	s.accept(sample(t, "1.2", firstSession, "tl", 1, redLight, 12, 0), phone, start)
	s.accept(sample(t, "1.2", firstSession, "hb", 2, 0, 0, 0), phone, start.Add(4*time.Second))
	if _, ok := s.takeRedVoice(start.Add(5 * time.Second)); ok {
		t.Fatal("heartbeat extended stale lamp data into a voice prompt")
	}
}

func TestRedVoiceResultBelongsToOriginalPhase(t *testing.T) {
	start := time.Now()
	s := &state{}
	streams := phoneStreams{{state: s}}
	s.accept(sample(t, "1.2", firstSession, "tl", 1, redLight, 7, 0), phone, start)
	phase, ok := s.takeRedVoice(start)
	if !ok || !redVoiceCurrent(streams, s, phase, start.Add(1500*time.Millisecond)) {
		t.Fatal("still the original phase inside the expanded window")
	}
	if redVoiceCurrent(streams, s, phase, start.Add(2*time.Second)) {
		t.Fatal("old query remains eligible at five seconds")
	}
	changed := start.Add(100 * time.Millisecond)
	s.accept(sample(t, "1.2", firstSession, "tl", 2, greenLight, 20, 0), phone, changed)
	if redVoiceCurrent(streams, s, phase, changed) {
		t.Fatal("green accepts an outstanding red voice result")
	}
	s.accept(sample(t, "1.2", firstSession, "tl", 3, redLight, 6, 0), phone, changed)
	newPhase, ok := s.takeRedVoice(changed)
	if !ok || newPhase == phase || redVoiceCurrent(streams, s, phase, changed) {
		t.Fatal("new red reused an outstanding voice result")
	}
}
