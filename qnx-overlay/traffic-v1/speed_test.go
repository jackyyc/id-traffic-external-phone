package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDisplaySpeedReplyAndVoiceGate(t *testing.T) {
	const valid = `{"type":"velocityPrimaryHiRes","unit":"kmPerHour","currentValue":%s}`
	for _, tc := range []struct {
		name, data string
		known      bool
		allow      bool
	}{
		{"stopped", fmt.Sprintf(valid, "0"), true, true},
		{"creeping", fmt.Sprintf(valid, "0.95"), true, true},
		{"threshold", fmt.Sprintf(valid, "1"), true, true},
		{"moving", fmt.Sprintf(valid, "1.01"), true, false},
		{"missing", "", false, true},
		{"null", fmt.Sprintf(valid, "null"), false, true},
		{"invalid", fmt.Sprintf(valid, "-1"), false, true},
		{"incorrect unit", `{"type":"velocityPrimaryHiRes","unit":"milesPerHour","currentValue":2}`, false, true},
		{"restricted", `{"type":"velocityPrimaryHiRes","unit":"kmPerHour","currentValue":2,"restrictionReason":"init"}`, false, true},
		{"duplicated", fmt.Sprintf(valid, "2") + "," + fmt.Sprintf(valid, "0"), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/DisplaySpeed/speeds/" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				fmt.Fprintf(w, `{"status":"ok","data":[%s]}`, tc.data)
			}))
			defer server.Close()
			speed, known := getDisplaySpeed(context.Background(), server.URL+"/DisplaySpeed/speeds/")
			if known != tc.known || redVoiceAllowed(known, speed) != tc.allow {
				t.Fatalf("speed=%v known=%t, want known=%t allow=%t", speed, known, tc.known, tc.allow)
			}
		})
	}
}

func TestDisplaySpeedTimeoutAndInvalidResponseAllowVoice(t *testing.T) {
	for _, tc := range []struct {
		name  string
		serve http.HandlerFunc
	}{
		{"timed out", func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				t.Error("followed a redirect")
			}
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		}},
		{"oversize", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, strings.Repeat(" ", maxSpeedBody+1))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(tc.serve)
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			speed, known := getDisplaySpeed(ctx, server.URL)
			if known || !redVoiceAllowed(known, speed) {
				t.Fatal("unavailable speed blocked voice")
			}
		})
	}
}
