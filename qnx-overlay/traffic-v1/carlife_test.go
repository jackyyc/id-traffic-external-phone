package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestReadCarLifeGuidance(t *testing.T) {
	for _, tc := range []struct {
		body       string
		connection carLifeConnection
		active     bool
		unknown    bool
	}{
		{`[]`, carLifeAbsent, false, false},
		{`[{"technology":"baiduCarlife","smartphoneRouteGuidanceActive":false}]`, carLifeConnected, false, false},
		{`[{"technology":"baiduCarlife","smartphoneRouteGuidanceActive":true}]`, carLifeConnected, true, false},
		{`[{"technology":"baiduCarlife"}]`, carLifeConnected, false, true},
		{`[{"technology":"appleCarPlay","smartphoneRouteGuidanceActive":true}]`, carLifeAbsent, false, false},
		{`[{"technology":"baiduCarlife","smartphoneRouteGuidanceActive":true},{"technology":"appleCarPlay"}]`, carLifeUnknown, true, false},
	} {
		connection, active, err := readCarLife(context.Background(), func(_ context.Context, port, path string, target any) error {
			if port != "49533" || path != "/smartphoneintegration/smartphoneIntegrationSessions/?$expand=1" {
				t.Fatal(port, path)
			}
			return json.Unmarshal([]byte(tc.body), target)
		})
		if connection != tc.connection || active != tc.active || (err != nil) != tc.unknown {
			t.Fatalf("%s: connection %d, navigation %t, error %v", tc.body, connection, active, err)
		}
	}
}

func TestThemeFactoryAndCarLifeOverlap(t *testing.T) {
	now := time.Now()
	s := themeSchedule{}
	if !s.observeNavigation(1, 1, "") || !s.due(now, "start") {
		t.Fatal("simultaneous starts did not register")
	}
	s.complete(now, true)
	if s.observeNavigation(0, 1, "bridge") || s.due(now, "start") || !s.due(now.Add(themeLiveInterval), "live") {
		t.Fatal("ending the factory route disturbed active CarLife guidance")
	}
	if s.observeNavigation(0, 0, "bridge") || s.due(now, "start") {
		t.Fatal("ending CarLife repeated the start query for the same phone")
	}
	if !s.observeNavigation(0, 2, "bridge") || !s.due(now, "start") {
		t.Fatal("the next CarLife route did not trigger start-mode reading")
	}
}

func TestNavLinkConsentAndExpiration(t *testing.T) {
	now := time.Now()
	s := &state{}
	p := sample(t, "1.2", firstSession, "hb", 1, 0, 0, 0)
	p.NavSync = true
	if !s.accept(p, phone, now) || s.navLinkEnabled(now) {
		t.Fatal("old bridge flags granted permission")
	}
	p = sample(t, "1.2", firstSession, "hb", 2, 0, 0, 0)
	p.NavLink = "on"
	p.NavLinkMAC = hex.EncodeToString(themeMAC("test", fmt.Sprintf("id6x-nav-link-v1\n%s\n%d\n%d\non", p.Session, *p.Seq, *p.Timestamp)))
	if !p.authenticatedNavLink("test") || p.authenticatedNavLink("other") {
		t.Fatal("invalid consent authentication")
	}
	tampered := p
	tampered.NavLink = "off"
	if tampered.authenticatedNavLink("test") {
		t.Fatal("changed consent retained a valid signature")
	}
	if !s.accept(p, phone, now) || !s.navLinkEnabled(now) {
		t.Fatal("signed opt-in did not take effect")
	}
	s.accept(sample(t, "1.2", firstSession, "hb", 3, 0, 0, 0), phone, now.Add(5*time.Second))
	if s.navLinkEnabled(now.Add(linkTTL)) {
		t.Fatal("unsigned heartbeat prolonged the opt-in")
	}
	p = sample(t, "1.2", firstSession, "hb", 4, 0, 0, 0)
	p.NavLink = "on"
	s.accept(p, phone, now.Add(7*time.Second))
	p = sample(t, "1.2", firstSession, "hb", 5, 0, 0, 0)
	p.NavLink = "off"
	s.accept(p, phone, now.Add(8*time.Second))
	if s.navLinkEnabled(now.Add(8 * time.Second)) {
		t.Fatal("explicit opt-out retained the lease")
	}
}

func TestRouteGuardProbeComparesProjectedActiveRoute(t *testing.T) {
	const matching = `[{"name":"car","activeRoute":{"id":"route-1","uri":"/navigation/routes/route-1"}}]`
	for _, check := range []struct {
		name, proxy string
		wantError   bool
	}{
		{"same active route", matching, false},
		{"lost route", `[{"name":"car"}]`, true},
		{"different route", `[{"name":"car","activeRoute":{"id":"route-2","uri":"/navigation/routes/route-2"}}]`, true},
	} {
		t.Run(check.name, func(t *testing.T) {
			get := func(_ context.Context, port, path string, target any) error {
				if path != "/guidance/drivingContexts?$fields=activeRoute" {
					t.Fatalf("unexpected route probe: %s", path)
				}
				switch port {
				case "49501":
					return json.Unmarshal([]byte(matching), target)
				case "49781":
					return json.Unmarshal([]byte(check.proxy), target)
				default:
					t.Fatalf("unexpected route probe port: %s", port)
					return nil
				}
			}
			if err := probeRouteGuard(context.Background(), get, true); (err != nil) != check.wantError {
				t.Fatalf("route probe error = %v, want error %v", err, check.wantError)
			}
		})
	}
}
