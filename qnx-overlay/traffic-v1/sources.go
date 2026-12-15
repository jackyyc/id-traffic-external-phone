package main

import (
	"errors"
	"net/netip"
	"strings"
	"time"
)

type phoneStream struct {
	ip    netip.Addr
	state *state
}

type phoneStreams []phoneStream

func newPhoneStreams(config string, yellow bool) (phoneStreams, error) {
	if config == "" {
		return phoneStreams{{state: &state{yellow: yellow}}}, nil
	}
	entries := strings.Split(config, ",")
	if len(entries) > 2 {
		return nil, errors.New("expected one or two phone IPv4 addresses")
	}
	var streams phoneStreams
	for _, entry := range entries {
		ip, err := netip.ParseAddr(entry)
		if err != nil || !ip.Is4() || streams.lookup(ip) != nil {
			return nil, errors.New("invalid or duplicate phone IPv4")
		}
		streams = append(streams, phoneStream{ip: ip, state: &state{yellow: yellow}})
	}
	return streams, nil
}

func (streams phoneStreams) lookup(ip netip.Addr) *state {
	if !ip.Is4() {
		return nil
	}
	for _, stream := range streams {
		if !stream.ip.IsValid() || stream.ip == ip {
			return stream.state
		}
	}
	return nil
}

func (streams phoneStreams) active(now time.Time) (*state, int) {
	for index, stream := range streams {
		if linked, _ := stream.state.inputStatus(now); linked {
			return stream.state, index
		}
	}
	return nil, 0
}

func (streams phoneStreams) current(now time.Time) view {
	stream, index := streams.active(now)
	if stream == nil {
		return view{index: -1}
	}
	display := stream.current(now)
	display.generation = display.generation<<1 | uint64(index)
	return display
}

func (s *state) linkStatus(now time.Time) (netip.Addr, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.relayStopped || !s.peer.IsValid() || !now.Before(s.lastMessage.Add(linkTTL)) {
		return netip.Addr{}, false
	}
	return s.peer.Addr().Unmap(), !s.lastTl.IsZero() && now.Before(s.lastTl.Add(lightTTL))
}

func (streams phoneStreams) summary(now time.Time) (activePhone, linkedPhones string, fresh bool) {
	var phones []string
	for _, stream := range streams {
		ip, currentFresh := stream.state.linkStatus(now)
		if !ip.IsValid() {
			continue
		}
		phones = append(phones, ip.String())
		if activePhone == "" {
			activePhone, fresh = phones[0], currentFresh
		}
	}
	return activePhone, strings.Join(phones, ","), fresh
}
