package main

import (
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"time"
)

func (p packet) probePayload() string {
	return fmt.Sprintf("%s\n%d\n%d\n%s", p.Session, *p.Seq, *p.Timestamp, p.Probe)
}

func (p packet) validProbe(token string) bool {
	signature, err := hex.DecodeString(p.ProbeMAC)
	return err == nil && hmac.Equal(signature, themeMAC(token, "id6x-probe-v1\n"+p.probePayload()))
}

func (p packet) probeReply(token, factory, carlife string, test bool) []byte {
	payload := fmt.Sprintf("id6x-probe-ack-v1\n%s\n%s\n%s\n%t", p.probePayload(), factory, carlife, test)
	data, _ := json.Marshal(map[string]any{
		"m": "probe_ack", "session_id": p.Session, "seq": *p.Seq, "ts": *p.Timestamp,
		"probe": p.Probe, "factory": factory, "carlife": carlife, "test_allowed": test,
		"mac": hex.EncodeToString(themeMAC(token, payload)),
	})
	return data
}

func (s *state) acceptProbe(p packet, peer netip.AddrPort, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Session == s.session && (peer != s.peer || *p.Seq <= s.seq) {
		return false
	}
	if s.probeSession == p.Session && (s.probePeer != peer || *p.Seq <= s.probeSeq) {
		return false
	}
	for _, retired := range s.retired {
		if p.Session == retired {
			return false
		}
	}
	s.probePeer, s.probeSession, s.probeSeq, s.probedAt = peer, p.Session, *p.Seq, now
	return true
}

func (s *state) currentProbe(peer netip.AddrPort, session string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.probePeer == peer && s.probeSession == session && now.Sub(s.probedAt) < linkTTL
}

func (s *state) stopRelay(p packet, peer netip.AddrPort, now time.Time, selected, optedIn bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Session != s.session || peer != s.peer || *p.Seq <= s.seq {
		return false
	}
	s.seq = *p.Seq
	if !s.relayStopped {
		if selected && optedIn && now.Before(s.navLinkUntil) {
			s.drainUntil = now.Add(30 * time.Second)
		}
		s.relayStopped = true
		s.navLinkUntil = time.Time{}
		s.lastTl = time.Time{}
		s.clear()
	}
	if !optedIn {
		s.drainUntil = time.Time{}
	}
	return now.Before(s.drainUntil)
}
