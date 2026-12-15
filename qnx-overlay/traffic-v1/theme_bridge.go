package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"sync/atomic"
	"time"
)

func themeMAC(token, message string) []byte {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte(message))
	return mac.Sum(nil)
}

func (p packet) themePayload() string {
	return fmt.Sprintf("id6x-theme-request-v1\n%s\n%d\n%d\n%s", p.Session, *p.Seq, *p.Timestamp, p.Theme)
}

func (p packet) validTheme(token string) bool {
	if p.Version != "1.2" || p.Kind != "hb" || (p.Theme != "get" && !validLayout(p.Theme)) || len(p.ThemeMAC) != 64 {
		return false
	}
	signature, err := hex.DecodeString(p.ThemeMAC)
	return err == nil && hmac.Equal(signature, themeMAC(token, p.themePayload()))
}

type themeRequest struct {
	packet packet
	peer   netip.AddrPort
	stream *state
}

type themeControl struct {
	path     string
	value    *atomic.Value
	applied  *atomic.Value
	requests chan themeRequest
}

func (c themeControl) reply(p packet, token, result string, active bool) []byte {
	selected := c.value.Load().(themeState)
	receipt := c.applied.Load().(renderedCard)
	applied := ""
	if receipt.variant >= 0 {
		applied = variants[receipt.variant].layout
	}
	activeFlag := 0
	if active {
		activeFlag = 1
	}
	payload := fmt.Sprintf("id6x-theme-reply-v1\n%s\n%d\n%d\n%s\n%s\n%s\n%s\n%d",
		p.Session, *p.Seq, *p.Timestamp, p.Theme, selected.layout, applied, result, activeFlag)
	data, _ := json.Marshal(struct {
		Kind    string `json:"m"`
		Session string `json:"session_id"`
		Seq     int32  `json:"seq"`
		Time    int64  `json:"ts"`
		Request string `json:"request"`
		Layout  string `json:"layout"`
		Applied string `json:"applied"`
		Result  string `json:"result"`
		Active  int    `json:"active"`
		MAC     string `json:"mac"`
	}{"theme", p.Session, *p.Seq, *p.Timestamp, p.Theme, selected.layout, applied,
		result, activeFlag, hex.EncodeToString(themeMAC(token, payload))})
	return data
}

func (c themeControl) run(ctx context.Context, sock *net.UDPConn, streams phoneStreams, token string) {
	for {
		select {
		case <-ctx.Done():
			return
		case request := <-c.requests:
			p := request.packet
			now := time.Now()
			if !request.stream.currentPeer(request.peer, p.Session, now) &&
				!request.stream.currentProbe(request.peer, p.Session, now) {
				continue
			}
			result := "ok"
			if p.Theme != "get" {
				result = c.setLayout(ctx, p.Theme)
			}
			active, _ := streams.active(time.Now())
			_ = sock.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			_, _ = sock.WriteToUDPAddrPort(c.reply(p, token, result, active == request.stream), request.peer)
		}
	}
}

func (c themeControl) setLayout(ctx context.Context, layout string) string {
	if c.path == "" {
		return "readonly"
	}
	unlock, err := controlLock()
	if err != nil {
		return "busy"
	}
	defer unlock()
	previous, err := readThemePreference(c.path)
	if err != nil {
		return "error"
	}
	save := func(value string) error { return writeAtomic(c.path, []byte(value+" "+previous.follow+"\n")) }
	if layout != previous.layout {
		if err := save(layout); err != nil {
			return "error"
		}
	}
	wait, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		selected := c.value.Load().(themeState)
		applied := c.applied.Load().(renderedCard)
		if selected.layout == layout && applied.variant >= 0 && variants[applied.variant].layout == layout {
			return "ok"
		}
		select {
		case <-tick.C:
		case <-wait.Done():
			if layout != previous.layout && save(previous.layout) != nil {
				return "error"
			}
			return "timeout"
		}
	}
}
