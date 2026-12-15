package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const (
	displaySpeedURL = "http://[fd53:7cb8:383:3::73]:29721/DisplaySpeed/speeds/"
	speedTimeout    = 350 * time.Millisecond
	maxSpeedBody    = 16 * 1024
)

var speedClient = &http.Client{
	Timeout:   speedTimeout,
	Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func readDisplaySpeed(ctx context.Context) (float64, bool) {
	return getDisplaySpeed(ctx, displaySpeedURL)
}

func getDisplaySpeed(ctx context.Context, endpoint string) (float64, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("Accept", "application/json")
	resp, err := speedClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSpeedBody+1))
	if err != nil || len(body) > maxSpeedBody {
		return 0, false
	}
	var reply struct {
		Status string
		Data   []struct {
			Type, Unit, RestrictionReason string
			CurrentValue                  *float64
		}
	}
	if json.Unmarshal(body, &reply) != nil || reply.Status != "ok" {
		return 0, false
	}
	var speed float64
	found := false
	for _, item := range reply.Data {
		if item.Type != "velocityPrimaryHiRes" {
			continue
		}
		if found || item.Unit != "kmPerHour" || item.RestrictionReason != "" ||
			item.CurrentValue == nil || *item.CurrentValue < 0 || *item.CurrentValue > 999 {
			return 0, false
		}
		speed, found = *item.CurrentValue, true
	}
	return speed, found
}
