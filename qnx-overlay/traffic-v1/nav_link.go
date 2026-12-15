package main

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
)

func probeRouteGuard(ctx context.Context, get rsiGetter, both bool) error {
	read := func(port string) (objectRef, error) {
		var contexts []struct {
			Name        string
			ActiveRoute *objectRef
		}
		// On S2995 the proxy response omits activeRoute when the request also specifies $expand.
		if err := get(ctx, port, "/guidance/drivingContexts?$fields=activeRoute", &contexts); err != nil {
			return objectRef{}, err
		}
		for _, item := range contexts {
			if item.Name == "car" {
				if item.ActiveRoute == nil {
					return objectRef{}, nil
				}
				return *item.ActiveRoute, nil
			}
		}
		return objectRef{}, fmt.Errorf("no car guidance context on %s", port)
	}
	origin, err := read("49501")
	if err != nil || !both {
		return err
	}
	proxy, err := read("49781")
	if err == nil && origin != proxy {
		return fmt.Errorf("route changed during proxy verification")
	}
	return err
}

func (p packet) authenticatedNavLink(token string) bool {
	if p.Version != "1.2" || p.Test || p.Theme != "" || (p.NavLink != "on" && p.NavLink != "off") {
		return false
	}
	signed, err := hex.DecodeString(p.NavLinkMAC)
	payload := fmt.Sprintf("id6x-nav-link-v1\n%s\n%d\n%d\n%s", p.Session, *p.Seq, *p.Timestamp, p.NavLink)
	return err == nil && hmac.Equal(signed, themeMAC(token, payload))
}

func (p packet) navLinkReceipt(token, state string) string {
	payload := fmt.Sprintf("id6x-nav-link-ack-v1\n%s\n%d\n%d\n%s\n%s", p.Session, *p.Seq, *p.Timestamp, p.NavLink, state)
	return hex.EncodeToString(themeMAC(token, payload))
}

func (s *state) navLinkEnabled(now time.Time) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Before(s.navLinkUntil)
}

const guardUnit = "id6x-traffic-route-guard.service"
const guardRuntime = "/run/id6x-traffic-route-guard"

type navLinkControl struct {
	enabled bool
	guard   bool
	carLife *carLifeStatus
	armed   atomic.Bool
	fault   atomic.Bool
}

func guardHas(name string) bool {
	_, err := os.Stat(guardRuntime + "/" + name)
	return err == nil
}

func (c *navLinkControl) status(peer *state, now time.Time) string {
	if !c.enabled || !peer.navLinkEnabled(now) {
		if c.guard && (guardHas("owner") || guardHas("proxy")) {
			if c.fault.Load() || guardHas("error") {
				return "cleanup_error"
			}
			return "stopping"
		}
		return "off"
	}
	switch c.carLife.connection(now) {
	case carLifeAbsent:
		return "standby"
	case carLifeConnected:
		if !c.guard {
			return "error"
		}
		if c.fault.Load() || guardHas("error") {
			return "error"
		}
		if c.armed.Load() && guardHas("ready") {
			return "ready"
		}
	}
	return "waiting"
}

func (c *navLinkControl) run(ctx context.Context, streams phoneStreams) {
	if !c.enabled || !c.guard {
		return
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	requested := false
	stopRetried := false
	var retryAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			peer, _ := streams.active(now)
			want := peer.navLinkEnabled(now) && c.carLife.connection(now) == carLifeConnected
			retryStop := !want && !stopRetried && !retryAt.IsZero() && !now.Before(retryAt)
			if want == requested && !retryStop {
				continue
			}
			requested = want
			action := "stop"
			limit := 7 * time.Second
			c.armed.Store(false)
			if retryStop {
				stopRetried = true
			} else {
				stopRetried = false
			}
			retryAt = time.Time{}
			if want {
				action = "start"
				limit = 2 * time.Second
			}
			call, cancel := context.WithTimeout(ctx, limit)
			cmd := exec.CommandContext(call, "/bin/systemctl", action, guardUnit)
			boundCommand(cmd)
			err := cmd.Run()
			if err != nil && ctx.Err() == nil {
				log.Printf("route protection %s: %v", action, err)
				if !want && !stopRetried {
					retryAt = time.Now().Add(2 * time.Second)
				}
			}
			c.fault.Store(err != nil)
			c.armed.Store(want && err == nil)
			cancel()
		}
	}
}
