package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRendererGreenTransitionLease(t *testing.T) {
	start := time.Now()
	for _, tc := range []struct{ seconds, delay, raw int }{
		{6, 0, 5000}, {5, 0, 6000}, {5, 250, 5750}, {5, 999, 5001},
		{5, 1000, 5000}, {4, 0, 5100}, {4, 99, 5001}, {4, 100, 5000},
		{3, 0, 4100},
	} {
		s := state{yellow: true}
		if !s.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, tc.seconds, 0), phone, start) {
			t.Fatal("packet rejected")
		}
		v := s.current(start.Add(time.Duration(tc.delay) * time.Millisecond))
		if v.lease.Milliseconds() != int64(tc.raw) {
			t.Fatalf("phase deadline changed: %+v, %v", tc, v.lease)
		}
		for range []string{"POLL"} {
			line, ms := rendererReply("test", 513, v, 2)
			if ms != 1000 || strings.Fields(line)[4] != "1000" {
				t.Fatalf("%+v: %q", tc, line)
			}
		}
	}
}

func TestRendererWireBoundaries(t *testing.T) {
	for _, us := range []int64{-1, 0, 999, 1000, 750999, 1000000, 1001000, 5000000, 5001000, 6000000} {
		v := view{index: 157, lease: time.Duration(us) * time.Microsecond}
		for _, poll := range []string{"POLL"} {
			line, ms := rendererReply("id", 42, v, 3)
			want, limit := "HIDE id 42 3\n", us/1000
			if limit > 1000 {
				limit = 1000
			}
			if limit > 0 {
				want = fmt.Sprintf("STATE id 42 157 %d 3\n", limit)
				if poll == "POLL2" {
					want = fmt.Sprintf("STATE2 id 42 157 %d 3 0\n", limit)
				}
			}
			if line != want || ms != limit {
				t.Fatalf("%s %d: %q (%d), want %q", poll, us, line, ms, want)
			}
		}
	}
	line, ms := rendererReply("id", 43, view{index: -1, lease: time.Second}, 0)
	if line != "HIDE id 43 0\n" || ms != 0 {
		t.Fatal(line, ms)
	}
}
