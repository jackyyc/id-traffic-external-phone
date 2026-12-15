package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestReadDestinationRequiresExplicitGuidanceState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    string
		wantReads int
		wantErr   bool
	}{
		{"explicit stop", `[{"guidanceActive":false}]`, 1, false},
		{"missing status", `[{}]`, 1, true},
		{"guiding without current route", `[{"guidanceActive":true}]`, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			get := func(_ context.Context, port, path string, dst any) error {
				reads++
				switch port {
				case "1337":
					return json.Unmarshal([]byte(tc.status), dst)
				case "49501":
					return json.Unmarshal([]byte(`[{"name":"car","activeRoute":null}]`), dst)
				default:
					t.Fatalf("unexpected RSI read: %s %s", port, path)
					return nil
				}
			}
			_, active, err := readDestination(context.Background(), get)
			if active || reads != tc.wantReads || (err != nil) != tc.wantErr {
				t.Fatalf("active=%v reads=%d err=%v", active, reads, err)
			}
		})
	}
}

func TestNavCancelRequiresConfirmedTransition(t *testing.T) {
	var nav navCache
	now := time.Now()
	dest := destination{"Test destination", 23, 113}
	seq, ts := int32(4), int64(1000)
	p := packet{Version: "1.2", NavSync: true, NavCancel: true, Seq: &seq, Timestamp: &ts}
	reply := func() map[string]any {
		t.Helper()
		raw := nav.reply(p, "test-token", now)
		if raw == nil {
			return nil
		}
		var outer struct{ Payload string }
		if err := json.Unmarshal(raw, &outer); err != nil {
			t.Fatal(err)
		}
		body, err := base64.StdEncoding.DecodeString(outer.Payload)
		if err != nil {
			t.Fatal(err)
		}
		var event map[string]any
		if err := json.Unmarshal(body, &event); err != nil {
			t.Fatal(err)
		}
		return event
	}
	update := func(d destination, active bool, err error) {
		now = now.Add(3 * time.Second)
		nav.update(d, active, err, now)
	}

	update(destination{}, false, nil)
	if got := reply(); got != nil {
		t.Fatalf("startup idle must not issue a command: %v", got)
	}
	update(dest, true, nil)
	start := reply()
	if start["name"] != dest.Name || start["op"] != nil {
		t.Fatalf("start must remain compatible with bridge 1.4: %v", start)
	}
	p.NavSeen = start["id"].(string)

	update(destination{}, false, nil)
	update(destination{}, false, errors.New("query timed out"))
	update(destination{}, false, nil)
	if got := reply(); got != nil {
		t.Fatalf("timeout must break consecutive confirmation: %v", got)
	}
	update(dest, true, nil)
	if got := reply(); got != nil {
		t.Fatalf("same destination must not be restarted after a transient failure: %v", got)
	}
	update(destination{}, false, nil)
	if got := reply(); got != nil {
		t.Fatalf("first inactive sample must not cancel: %v", got)
	}
	update(destination{}, false, nil)
	p.NavCancel = false
	if got := reply(); got != nil {
		t.Fatalf("bridge without cancellation support received an event: %v", got)
	}
	p.NavCancel = true
	seen := p.NavSeen
	p.NavSeen = ""
	if got := reply(); got != nil {
		t.Fatalf("new bridge session received cancellation: %v", got)
	}
	p.NavSeen = seen
	stop := reply()
	if stop["op"] != "cancel" || stop["id"] == start["id"] || stop["name"] != nil || stop["lat"] != nil {
		t.Fatalf("bad cancellation event: %v", stop)
	}
	p.NavSeen = stop["id"].(string)
	if got := reply(); got != nil {
		t.Fatalf("acknowledged cancellation repeated: %v", got)
	}
	p.NavSeen = seen
	now = now.Add(navCancelTTL)
	update(destination{}, false, nil)
	if got := reply(); got != nil {
		t.Fatalf("expired cancellation repeated after a fresh idle poll: %v", got)
	}
	update(dest, true, nil)
	if got := reply(); got["name"] != dest.Name || got["id"] == start["id"] {
		t.Fatalf("same destination could not be started again after cancellation: %v", got)
	}
}
