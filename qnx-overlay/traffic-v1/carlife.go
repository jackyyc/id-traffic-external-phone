package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

const carLifeStateTTL = 12 * time.Second

type carLifeConnection int

const (
	carLifeUnknown carLifeConnection = iota
	carLifeAbsent
	carLifeConnected
)

type carLifeStatus struct {
	mu        sync.Mutex
	sampled   time.Time
	connected carLifeConnection
	guidance  guidanceSession
}

func readCarLife(ctx context.Context, get rsiGetter) (carLifeConnection, bool, error) {
	var sessions []struct {
		Technology                    string
		SmartphoneRouteGuidanceActive *bool
	}
	if err := get(ctx, "49533", "/smartphoneintegration/smartphoneIntegrationSessions/?$expand=1", &sessions); err != nil {
		return carLifeUnknown, false, err
	}
	connection := carLifeAbsent
	active, other, incomplete := false, false, false
	for _, s := range sessions {
		switch s.Technology {
		case "baiduCarlife":
			connection = carLifeConnected
			if s.SmartphoneRouteGuidanceActive == nil {
				incomplete = true
			} else if *s.SmartphoneRouteGuidanceActive {
				active = true
			}
		case "":
			incomplete = true
			other = true
		default:
			other = true
		}
	}
	if other && (connection == carLifeConnected || incomplete) {
		connection = carLifeUnknown
	}
	if !active && incomplete {
		return connection, false, errors.New("incomplete CarLife guidance state")
	}
	return connection, active, nil
}

func (s *carLifeStatus) poll(ctx context.Context) {
	for ctx.Err() == nil {
		connection, active, err := readCarLife(ctx, rsiGet)
		s.mu.Lock()
		if connection != carLifeUnknown || err == nil {
			s.connected = connection
			s.sampled = time.Now()
		}
		s.guidance.observe(active, err)
		s.mu.Unlock()
		delay := 3 * time.Second
		if err != nil {
			delay = 6 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *carLifeStatus) connection(now time.Time) carLifeConnection {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.sampled) >= carLifeStateTTL {
		return carLifeUnknown
	}
	return s.connected
}
