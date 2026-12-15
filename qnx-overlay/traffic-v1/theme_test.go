package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReadThemeColor(t *testing.T) {
	for _, tc := range []struct{ name, want string }{{"daymode", "day"}, {"nightmode", "night"}, {"auto", ""}, {"", ""}} {
		got, err := readThemeColor(context.Background(), func(_ context.Context, port, path string, target any) error {
			if port != "49270" || path != "/hmiintegration/dayNight/" {
				t.Fatalf("unexpected query %s %s", port, path)
			}
			*target.(*[]struct{ Name string }) = []struct{ Name string }{{tc.name}}
			return nil
		})
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Fatalf("%s: got %q, %v", tc.name, got, err)
		}
	}
}

func TestThemeSchedule(t *testing.T) {
	now := time.Unix(100, 0)
	s := themeSchedule{}
	if s.due(now, "live") || !s.observe(1, "") || !s.due(now, "start") {
		t.Fatal("only a confirmed session starts detection")
	}
	s.complete(now, false)
	if s.due(now, "start") || !s.due(now.Add(themeRetryInterval), "start") {
		t.Fatal("failed start lookup should allow a bounded retry")
	}
	s.complete(now, true)
	if s.observe(1, "other-phone") || s.due(now.Add(time.Hour), "start") || s.due(now, "live") || !s.due(now.Add(themeLiveInterval), "live") {
		t.Fatal("factory session must retain the settled color or poll by strategy")
	}
	if !s.observe(0, "") || s.due(now, "live") || !s.observe(2, "") || !s.due(now, "start") {
		t.Fatal("ending guidance stops lookups and the next session starts a new one")
	}
	if !s.observe(0, "phone/session") || !s.due(now, "start") {
		t.Fatal("standalone phone should trigger a first lookup")
	}
	s.complete(now, true)
	if s.observe(0, "") || s.due(now.Add(time.Hour), "live") || s.observe(0, "phone/session") || s.due(now.Add(time.Hour), "start") {
		t.Fatal("temporary absence of light must not start a new phone session")
	}
}

func TestGuidanceSession(t *testing.T) {
	s := guidanceSession{}
	s.observe(true, nil)
	first := s.current()
	s.observe(false, nil)
	s.observe(false, errors.New("timeout"))
	s.observe(false, nil)
	s.observe(true, nil)
	if first == 0 || s.current() != first {
		t.Fatal("an uncertain or brief interruption must preserve guidance")
	}
	s.observe(false, nil)
	s.observe(false, nil)
	if s.current() != 0 {
		t.Fatal("confirmed guidance end was ignored")
	}
	s.observe(true, nil)
	if s.current() <= first {
		t.Fatal("restart must have a new guidance session")
	}
}
