package main

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"testing"
	"time"
)

func TestBridgeProbeStopAndCancel(t *testing.T) {
	streams, err := newPhoneStreams("10.173.189.12,10.173.189.13", true)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	primary, secondary := streams[0].state, streams[1].state
	secondaryPhone := netip.MustParseAddrPort("10.173.189.13:52000")
	secondary.accept(sample(t, "1.2", nextSession, "tl", 1, redLight, 45, 0), secondaryPhone, start)
	p := sample(t, "1.2", firstSession, "hb", 1, 0, 0, 0)
	p.Kind, p.Probe = "probe", "watch"
	p.ProbeMAC = hex.EncodeToString(themeMAC("test", "id6x-probe-v1\n"+p.probePayload()))
	if !p.validProbe("test") || !primary.acceptProbe(p, phone, start) || primary.acceptProbe(p, phone, start) {
		t.Fatal("a valid probe must be accepted once")
	}
	p.Probe = "stop"
	if p.validProbe("test") {
		t.Fatal("changing the probe action retained a valid signature")
	}
	if active, _ := streams.active(start); active != secondary {
		t.Fatal("a higher-priority standby phone displaced a sender")
	}

	relay := sample(t, "1.2", firstSession, "hb", 2, 0, 0, 0)
	relay.NavLink = "on"
	primary.accept(relay, phone, start)
	stop := sample(t, "1.2", firstSession, "hb", 4, 0, 0, 0)
	stop.Kind, stop.Probe = "probe", "stop"
	stop.NavSync, stop.NavCancel, stop.NavSeen = true, true, "previous-route"
	if !primary.stopRelay(stop, phone, start, true, true) {
		t.Fatal("stopping the selected phone discarded its authorized cancellation")
	}
	if active, _ := streams.active(start); active != secondary || primary.navLinkEnabled(start) {
		t.Fatal("stopped relay kept its priority or navigation opt-in lease")
	}
	if primary.accept(sample(t, "1.2", firstSession, "tl", 3, redLight, 8, 0), phone, start) {
		t.Fatal("an in-flight light reopened the stopped stream")
	}

	nav := navCache{state: "active", id: "cancel-event", updated: start, cancelUntil: start.Add(time.Second)}
	if reply := nav.replyOperation(stop, "test", start, true); reply != nil {
		t.Fatal("stopped relay received a new navigation destination")
	}
	nav.state = "idle"
	var envelope map[string]string
	if err := json.Unmarshal(nav.replyOperation(stop, "test", start, true), &envelope); err != nil {
		t.Fatal(err)
	}
	body, err := base64.StdEncoding.DecodeString(envelope["payload"])
	if err != nil {
		t.Fatal(err)
	}
	var operation struct{ Op string }
	if err := json.Unmarshal(body, &operation); err != nil || operation.Op != "cancel" {
		t.Fatalf("cancellation was not delivered: %s", body)
	}
	newHeartbeat := sample(t, "1.2", firstSession, "hb", 5, 0, 0, 0)
	if !primary.accept(newHeartbeat, phone, start) {
		t.Fatal("a new explicit heartbeat could not resume forwarding")
	}
}

func TestGuidanceProbeStates(t *testing.T) {
	s := &guidanceSession{}
	if got := s.status(time.Now()); got != "unknown" {
		t.Fatal(got)
	}
	s.observe(true, nil)
	s.observe(false, nil)
	if got := s.status(time.Now()); got != "active" {
		t.Fatal(got)
	}
	s.observe(false, nil)
	if got := s.status(time.Now()); got != "idle" {
		t.Fatal(got)
	}
	if got := s.status(time.Now().Add(carLifeStateTTL)); got != "unknown" {
		t.Fatal(got)
	}
}
