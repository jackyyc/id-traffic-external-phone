package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"sync"
	"time"
	"unicode/utf8"
)

const lightTTL = 5 * time.Second
const linkTTL = 6 * time.Second
const maxPacket = 2048
const transitionTolerance = 600 * time.Millisecond
const greenZeroHold = 800 * time.Millisecond
const yellowEndHold = 350 * time.Millisecond
const renderPollAllowance = 300 * time.Millisecond

const (
	redLight    = 1
	yellowLight = 2
	greenLight  = 4

	redMaxSeconds      = 150
	redOverflowIndex   = redMaxSeconds + 1
	greenOffset        = redOverflowIndex + 1
	greenOverflowIndex = greenOffset + 100
	yellowOffset       = greenOverflowIndex + 1
	yellowSeconds      = 4
	yellowDuration     = yellowSeconds * time.Second
	frameCount         = yellowOffset + yellowSeconds
)

type packet struct {
	Probe      string
	ProbeMAC   string
	Theme      string `json:"theme"`
	ThemeMAC   string `json:"theme_mac"`
	Test       bool   `json:"test"`
	NavCancel  bool   `json:"nav_cancel"`
	NavSync    bool   `json:"nav_sync"`
	NavSeen    string `json:"nav_seen"`
	NavLink    string `json:"nav_link"`
	NavLinkMAC string `json:"nav_link_mac"`
	Kind       string `json:"m"`
	Version    string `json:"v"`
	Token      string `json:"tok"`
	Seq        *int32 `json:"seq"`
	Timestamp  *int64 `json:"ts"`
	Session    string `json:"session_id,omitempty"`
	Age        *int   `json:"age_ms,omitempty"`
	Key        *int   `json:"kt"`
	Light      *int   `json:"st"`
	Seconds    *int32 `json:"red"`
}

func parse(data []byte, token string) (packet, error) {
	var p packet
	if len(data) > maxPacket || !utf8.Valid(data) {
		return p, errors.New("invalid packet size or UTF-8")
	}
	// Decode one object and reject duplicate keys, at the top level.
	d := json.NewDecoder(bytes.NewReader(data))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return p, errors.New("expected object")
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return p, err
		}
		key := k.(string)
		if _, ok := fields[key]; ok {
			return p, errors.New("duplicate key")
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return p, err
		}
		fields[key] = value
	}
	if _, err = d.Token(); err != nil {
		return p, err
	}
	if _, err = d.Token(); err != io.EOF {
		return p, errors.New("unexpected trailing data")
	}
	// Only exact wire names are accepted. Unknown fields are ignored.
	keys := map[string]any{"m": &p.Kind, "v": &p.Version, "tok": &p.Token, "seq": &p.Seq,
		"nav_sync": &p.NavSync, "nav_cancel": &p.NavCancel, "nav_seen": &p.NavSeen, "ts": &p.Timestamp, "session_id": &p.Session, "age_ms": &p.Age, "kt": &p.Key, "st": &p.Light, "red": &p.Seconds,
		"theme": &p.Theme, "theme_mac": &p.ThemeMAC, "test": &p.Test, "nav_link": &p.NavLink, "nav_link_mac": &p.NavLinkMAC,
		"probe": &p.Probe, "probe_mac": &p.ProbeMAC}
	for k, v := range keys {
		if raw, ok := fields[k]; ok {
			if err = json.Unmarshal(raw, v); err != nil {
				return p, err
			}
		}
	}
	if p.Token != token || (p.Kind != "tl" && p.Kind != "hb" && p.Kind != "probe") ||
		p.Seq == nil || *p.Seq < 0 || p.Timestamp == nil || *p.Timestamp < 0 {
		return p, errors.New("invalid envelope")
	}
	switch p.Version {
	case "1.0", "1.1":
		p.Session = ""
		p.Age = nil
	case "1.2":
		if len(p.Session) != 32 {
			return p, errors.New("invalid session")
		}
		for _, c := range p.Session {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return p, errors.New("invalid session")
			}
		}
		if p.Kind == "tl" && (p.Age == nil || *p.Age < 0 || *p.Age > 60000) {
			return p, errors.New("invalid source age")
		}
	default:
		return p, errors.New("unsupported version")
	}
	if p.Kind == "tl" && (p.Key == nil || *p.Key != 60073 || p.Light == nil) {
		return p, errors.New("invalid traffic-light message")
	}
	if p.Test && (p.Version != "1.2" || p.Kind != "tl" || p.Seconds == nil ||
		(*p.Light != -1 && (*p.Light != redLight || *p.Seconds < 0 || *p.Seconds > 100))) {
		return p, errors.New("invalid display test")
	}
	if p.Kind == "probe" && (p.Version != "1.2" || p.Test || p.Theme != "" ||
		(p.Probe != "watch" && p.Probe != "stop" && p.Probe != "test")) {
		return p, errors.New("invalid probe")
	}
	return p, nil
}

type state struct {
	mu      sync.Mutex
	peer    netip.AddrPort
	session string
	// Recent retired sessions remain ineligible even after the active stream expires.
	retired              []string
	seq                  int32
	lastMessage          time.Time
	navLinkUntil         time.Time
	lastTl               time.Time
	endsAt               time.Time
	validUntil           time.Time
	light                int
	generation           uint64
	yellow               bool
	yellowTransitionSeen bool
	redPrompted          bool
	redPhase             uint64
	testing              bool
	probePeer            netip.AddrPort
	probeSession         string
	probeSeq             int32
	probedAt             time.Time
	drainUntil           time.Time
	relayStopped         bool
	yellowConfirmed      bool
}

type view struct {
	index      int
	lease      time.Duration
	generation uint64
}

func (s *state) accept(p packet, peer netip.AddrPort, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.retired {
		if p.Session == id {
			return false
		}
	}
	active := s.peer.IsValid() && now.Before(s.lastMessage.Add(linkTTL))
	same := s.peer == peer && s.session == p.Session
	// A restarted bridge may change UDP port. Only a fresh, explicit session
	// from the same address can replace a still-active versioned sender.
	if active && !same && (s.peer.Addr() != peer.Addr() || s.session == "" || p.Session == "" || s.session == p.Session) {
		return false
	}
	if same && (active || p.Session != "") && *p.Seq <= s.seq {
		return false
	}
	if s.relayStopped && same && p.Kind != "hb" {
		// Reopening a stream requires a new heartbeat, not an in-flight light.
		return false
	}
	if !same || !active {
		if !same && s.session != "" && s.session != p.Session {
			if len(s.retired) == 64 {
				s.retired = s.retired[1:]
			}
			s.retired = append(s.retired, s.session)
		}
		s.peer, s.session = peer, p.Session
		s.navLinkUntil = time.Time{}
		s.drainUntil = time.Time{}
		s.clear()
		s.lastTl = time.Time{}
	}
	s.relayStopped = false
	s.drainUntil = time.Time{}
	s.seq = *p.Seq
	s.lastMessage = now
	switch p.NavLink {
	case "on":
		s.navLinkUntil = now.Add(linkTTL)
	case "off":
		s.navLinkUntil = time.Time{}
	}
	if p.Kind == "hb" {
		return true
	}
	if s.testing != p.Test {
		s.clear()
		s.testing = p.Test
	}
	age := time.Duration(0)
	if p.Age != nil {
		age = time.Duration(*p.Age) * time.Millisecond
	}
	received := now.Add(-age)
	s.lastTl = received
	light := *p.Light
	if light == -1 && p.Seconds != nil && age < lightTTL && s.keepYellowTransition(now, received, *p.Seconds) {
		return true
	}
	// Other explicit off/unknown states withdraw the current card.
	if p.Seconds == nil || *p.Seconds < 0 || age >= lightTTL ||
		(light != redLight && light != greenLight && !(light == yellowLight && s.yellow && *p.Seconds <= 5)) {
		s.clear()
		return true
	}
	end := received.Add(time.Duration(*p.Seconds) * time.Second)
	if light == yellowLight {
		if s.light == greenLight && !s.endsAt.After(s.validUntil) &&
			!received.Before(s.endsAt.Add(-transitionTolerance)) &&
			now.Before(s.endsAt.Add(yellowDuration)) {
			s.yellowConfirmed = true
			return true
		}
		// A yellow report cannot restart the four-second countdown from a
		// tracked green phase, or repeat a standalone yellow after it expires.
		if s.light == yellowLight || s.light == redLight && now.Before(s.validUntil) ||
			s.light == greenLight && (now.Before(s.validUntil) || !s.endsAt.After(s.validUntil)) {
			return true
		}
		if *p.Seconds > 0 {
			end = received.Add(yellowDuration)
		}
	} else if s.yellow && light == greenLight && *p.Seconds == 0 &&
		(s.light == yellowLight || s.light == greenLight && !s.endsAt.After(s.validUntil) && !s.endsAt.After(end)) {
		// Repeated green zero reports must not replay yellow after its deadline.
		return true
	}
	if light == redLight && (s.light != redLight || !now.Before(s.validUntil) ||
		!received.Before(s.endsAt) && time.Duration(*p.Seconds)*time.Second > redVoiceWindowStart) {
		s.redPrompted = false
		s.redPhase++
	}
	s.endsAt = end
	s.validUntil = received.Add(lightTTL)
	s.light = light
	s.yellowTransitionSeen = false
	s.yellowConfirmed = false
	return true
}

// The capture has 4/0 -> -1/2 -> -1/1 -> -1/0 at roughly one-second
// intervals. Recognize those envelopes only within an existing green-to-yellow
// window. The last zero cannot qualify by itself and no packet extends the window.
func (s *state) keepYellowTransition(now, received time.Time, seconds int32) bool {
	if !s.yellow || s.testing || s.light != greenLight || s.endsAt.After(s.validUntil) ||
		now.Before(s.endsAt) || !now.Before(s.endsAt.Add(yellowDuration)) ||
		seconds < 0 || seconds > 2 || (seconds == 0 && !s.yellowTransitionSeen) {
		return false
	}
	expected := s.endsAt.Add(time.Duration(3-seconds) * time.Second)
	if delta := received.Sub(expected); delta < -transitionTolerance || delta > transitionTolerance {
		return false
	}
	s.yellowTransitionSeen = true
	return true
}

func (s *state) clear() {
	s.generation++
	s.light = 0
	s.yellowTransitionSeen = false
	s.yellowConfirmed = false
	s.redPrompted = false
	s.endsAt = time.Time{}
	s.validUntil = time.Time{}
}

func (s *state) currentPeer(peer netip.AddrPort, session string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.relayStopped && s.peer == peer && s.session == session && now.Before(s.lastMessage.Add(linkTTL))
}

func (s *state) current(now time.Time) view {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := view{index: -1, generation: s.generation}
	linkDeadline := s.lastMessage.Add(linkTTL)
	if s.relayStopped || !now.Before(linkDeadline) {
		return result
	}
	deadline := s.validUntil
	if s.yellow && s.light == greenLight && !s.endsAt.After(s.validUntil) {
		holdUntil := s.endsAt.Add(greenZeroHold)
		yellowEnd := s.endsAt.Add(yellowDuration)
		switch {
		case !s.yellowConfirmed && now.Before(holdUntil):
			result.index = greenOffset + secondsLeft(s.endsAt, now)
			if result.index > greenOverflowIndex {
				result.index = greenOverflowIndex
			}
			// QNX polls every 250ms. Bridge one poll across a planned frame
			// change, while still bounding the independent link deadline.
			deadline = holdUntil.Add(renderPollAllowance)
		case now.Before(yellowEnd.Add(yellowEndHold)):
			result.index = yellowFrame(yellowEnd, now)
			deadline = yellowEnd.Add(yellowEndHold)
		}
	} else if now.Before(deadline) {
		remaining := secondsLeft(s.endsAt, now)
		switch s.light {
		case redLight:
			result.index = remaining
			if result.index > redOverflowIndex {
				result.index = redOverflowIndex
			}
		case greenLight:
			result.index = greenOffset + remaining
			if result.index > greenOverflowIndex {
				result.index = greenOverflowIndex
			}
			if s.yellow && s.endsAt.Before(deadline) {
				deadline = s.endsAt
			}
		case yellowLight:
			deadline = s.endsAt.Add(yellowEndHold)
			if now.Before(deadline) {
				result.index = yellowFrame(s.endsAt, now)
			}
		}
	}
	if result.index >= 0 {
		if linkDeadline.Before(deadline) {
			deadline = linkDeadline
		}
		result.lease = deadline.Sub(now)
	}
	return result
}

func yellowFrame(end, now time.Time) int {
	remaining := secondsLeft(end, now)
	switch {
	case remaining < 1:
		return yellowOffset
	case remaining > yellowSeconds:
		return yellowOffset + yellowSeconds - 1
	default:
		return yellowOffset + remaining - 1
	}
}

func secondsLeft(end, now time.Time) int {
	remaining := end.Sub(now)
	if remaining <= 0 {
		return 0
	}
	return int((remaining + time.Second - 1) / time.Second)
}
