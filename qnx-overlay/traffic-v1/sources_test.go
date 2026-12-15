package main

import (
	"net/netip"
	"testing"
	"time"
)

func TestPhoneStreamsPrioritizeConfiguredPhone(t *testing.T) {
	streams, err := newPhoneStreams("10.173.189.10,10.173.189.11", true)
	if err != nil {
		t.Fatal(err)
	}
	oppo := netip.MustParseAddrPort("10.173.189.10:53000")
	original := netip.MustParseAddrPort("10.173.189.11:54000")
	first, second := streams.lookup(oppo.Addr()), streams.lookup(original.Addr())
	if first == nil || second == nil || first == second ||
		streams.lookup(netip.MustParseAddr("10.173.189.12")) != nil {
		t.Fatal("phone allowlist did not produce distinct streams")
	}
	start := time.Now()
	green := sample(t, "1.2", firstSession, "tl", 1, greenLight, 40, 0)
	red := sample(t, "1.2", firstSession, "tl", 1, redLight, 39, 0)
	second.accept(green, original, start)
	fallback := streams.current(start)
	if fallback.index != greenOffset+40 {
		t.Fatalf("wrong fallback frame: %+v", fallback)
	}
	now := start.Add(time.Second)
	first.accept(sample(t, "1.2", firstSession, "hb", 0, 0, 0, 0), oppo, now)
	if v := streams.current(now); v.index != -1 {
		t.Fatalf("primary heartbeat incorrectly borrowed fallback lamp: %+v", v)
	}
	if !first.accept(red, oppo, now) {
		t.Fatal("independent phone was rejected at the same session and sequence")
	}
	primary := streams.current(now)
	if primary.index != 39 || primary.generation == fallback.generation {
		t.Fatalf("primary did not switch and invalidate fallback frames: %+v", primary)
	}
	if active, linked, fresh := streams.summary(now); active != "10.173.189.10" ||
		linked != "10.173.189.10,10.173.189.11" || !fresh {
		t.Fatalf("unexpected link summary %q %q %t", active, linked, fresh)
	}
	second.accept(sample(t, "1.2", firstSession, "tl", 2, greenLight, 22, 0), original, now.Add(5*time.Second))
	if v := streams.current(now.Add(linkTTL)); v.index != greenOffset+21 {
		t.Fatalf("live fallback was not selected after primary timed out: %+v", v)
	}
	for _, config := range []string{"10.173.189.10,10.173.189.10", "10.173.189.10,",
		"10.173.189.10,10.173.189.11,10.173.189.12", "::1"} {
		if _, err := newPhoneStreams(config, true); err == nil {
			t.Fatalf("accepted invalid allowlist %q", config)
		}
	}
}
