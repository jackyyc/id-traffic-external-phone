package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const (
	themeCheckInterval = 500 * time.Millisecond
	themeLiveInterval  = 15 * time.Second
	themeRetryInterval = 3 * time.Second
)

// Variant order also defines the renderer protocol and the asset ID concatenation.
var variants = [...]struct{ layout, color string }{
	{"left", "night"}, {"left", "day"}, {"right", "night"}, {"right", "day"},
	{"center", "shared"},
}

type themePreference struct{ layout, follow string }

type themeState struct {
	themePreference
	color, source string
}

func (t themeState) variant() int {
	for i, v := range variants {
		if v.layout == t.layout && (v.color == t.color || v.color == "shared") {
			return i
		}
	}
	return 0
}

func readThemePreference(path string) (themePreference, error) {
	if path == "" {
		return themePreference{"left", "start"}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return themePreference{}, err
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 || !validLayout(fields[0]) ||
		(fields[1] != "start" && fields[1] != "live") {
		return themePreference{}, errors.New("invalid theme preference")
	}
	return themePreference{fields[0], fields[1]}, nil
}

func validLayout(layout string) bool {
	return layout == "left" || layout == "center" || layout == "right"
}

func readThemeColor(ctx context.Context, get rsiGetter) (string, error) {
	var values []struct{ Name string }
	if err := get(ctx, "49270", "/hmiintegration/dayNight/", &values); err != nil {
		return "", err
	}
	if len(values) != 0 {
		switch values[0].Name {
		case "daymode":
			return "day", nil
		case "nightmode":
			return "night", nil
		}
	}
	return "", errors.New("unknown factory theme")
}

type themeScope struct {
	factory uint64
	carLife uint64
	phone   string
}

type themeSchedule struct {
	scope    themeScope
	eligible bool
	serial   uint64
	attempts int
	next     time.Time
}

func (s *themeSchedule) observe(factory uint64, phone string) bool {
	return s.observeNavigation(factory, 0, phone)
}

func (s *themeSchedule) observeNavigation(factory, carLife uint64, phone string) bool {
	s.eligible = factory != 0 || carLife != 0 || phone != ""
	scope := themeScope{factory: factory, carLife: carLife, phone: phone}
	if phone == "" {
		// A gap between intersections does not end the forwarding session.
		scope.phone = s.scope.phone
	}
	if scope == s.scope {
		return false
	}
	started := (factory != 0 && factory != s.scope.factory) ||
		(carLife != 0 && carLife != s.scope.carLife) || (factory == 0 && carLife == 0 && phone != "" && phone != s.scope.phone)
	s.scope = scope
	if !started && s.eligible {
		return false
	}
	s.serial++
	s.attempts = 0
	s.next = time.Time{}
	return true
}

func (s *themeSchedule) due(now time.Time, follow string) bool {
	return s.eligible && !now.Before(s.next) && (follow == "live" || s.attempts < 2)
}

func (s *themeSchedule) complete(now time.Time, success bool) {
	if success {
		s.attempts = 2
	} else if s.attempts < 2 {
		s.attempts++
	}
	delay := themeLiveInterval
	if s.attempts == 1 {
		delay = themeRetryInterval
	}
	s.next = now.Add(delay)
}

func (streams phoneStreams) themeSession(now time.Time) string {
	stream, _ := streams.active(now)
	if stream == nil || stream.current(now).index < 0 {
		return ""
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.session != "" {
		return stream.peer.Addr().String() + "/" + stream.session
	}
	return stream.peer.String()
}

func followTheme(ctx context.Context, path string, value *atomic.Value, guidance *guidanceSession, carLife *carLifeStatus, streams phoneStreams) {
	type result struct {
		serial uint64
		color  string
	}
	results := make(chan result, 1)
	tick := time.NewTicker(themeCheckInterval)
	defer tick.Stop()
	schedule := themeSchedule{}
	pending := false
	theme := value.Load().(themeState)
	observe := func(now time.Time) {
		if schedule.observeNavigation(guidance.fresh(now), carLife.guidance.fresh(now), streams.themeSession(now)) && schedule.eligible {
			theme.source = "fallback"
			value.Store(theme)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case read := <-results:
			pending = false
			now := time.Now()
			observe(now)
			if read.serial != schedule.serial {
				continue
			}
			schedule.complete(now, read.color != "")
			if read.color != "" {
				theme.color, theme.source = read.color, "factory"
			} else {
				theme.source = "fallback"
			}
			value.Store(theme)
		case now := <-tick.C:
			observe(now)
			if pref, err := readThemePreference(path); err == nil && pref != theme.themePreference {
				if theme.follow != pref.follow && pref.follow == "live" {
					schedule.next = time.Time{}
				}
				theme.themePreference = pref
				value.Store(theme)
			}
			if !pending && schedule.due(now, theme.follow) {
				pending = true
				go func(serial uint64) {
					color, _ := readThemeColor(ctx, rsiGet)
					results <- result{serial, color}
				}(schedule.serial)
			}
		}
	}
}
