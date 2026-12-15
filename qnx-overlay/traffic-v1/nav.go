package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const rsiPath = "/lge/app_ro/bin/rsi-send"
const navTTL = 8 * time.Second
const navCancelTTL = 30 * time.Second

var routeURI = regexp.MustCompile(`^/routing/routes/[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)
var placeURI = regexp.MustCompile(`^/places/locations/[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)
var uuid = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

type destination struct {
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}
type navCache struct {
	mu              sync.Mutex
	state           string
	lastGood        destination
	id              string
	updated         time.Time
	inactiveSamples int
	cancelUntil     time.Time
}

// guidanceSession tracks the factory guidance state independently of route lookup.
type guidanceSession struct {
	mu       sync.Mutex
	active   bool
	id       uint64
	inactive int
	sampled  time.Time
}

func (s *guidanceSession) observe(active bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.inactive = 0
		return
	}
	s.sampled = time.Now()
	if active {
		s.inactive = 0
		if !s.active {
			s.active = true
			s.id++
		}
	} else if s.active {
		s.inactive++
		if s.inactive == 2 {
			s.active = false
		}
	}
}

func (s *guidanceSession) fresh(now time.Time) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active && now.Sub(s.sampled) < carLifeStateTTL {
		return s.id
	}
	return 0
}

func (s *guidanceSession) current() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		return s.id
	}
	return 0
}

func (s *guidanceSession) status(now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case now.Sub(s.sampled) >= carLifeStateTTL:
		return "unknown"
	case s.active:
		return "active"
	default:
		return "idle"
	}
}

type rsiGetter func(context.Context, string, string, any) error
type cappedBuffer struct{ bytes.Buffer }

func (c *cappedBuffer) Write(b []byte) (int, error) {
	if len(b) > 128*1024-c.Len() {
		return 0, io.ErrShortWrite
	}
	return c.Buffer.Write(b)
}
func rsiGet(ctx context.Context, port, path string, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, rsiPath, "--pretty", "-h", "localhost", "-p", port, "get", path)
	boundCommand(cmd)
	cmd.WaitDelay = 300 * time.Millisecond
	var out cappedBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return err
	}
	data := bytes.TrimSpace(out.Bytes())
	if len(data) == 0 {
		return errors.New("empty RSI reply")
	}
	if data[0] != '{' {
		head, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(bytes.TrimSpace(head)) != "status:200" {
			return errors.New("RSI status not 200")
		}
		data = rest
	}
	var response struct {
		Status string
		Data   json.RawMessage
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return err
	}
	if response.Status != "ok" || len(response.Data) == 0 || bytes.Equal(response.Data, []byte("null")) {
		return errors.New("no RSI data")
	}
	return json.Unmarshal(response.Data, dst)
}

type objectRef struct {
	ID   string
	URI  string
	Name string
}
type location struct {
	objectRef
	Position string
	POIName  objectRef
}

func readDestination(ctx context.Context, get rsiGetter) (destination, bool, error) {
	active, err := readGuidance(ctx, get)
	if err != nil || !active {
		return destination{}, false, err
	}
	return readActiveDestination(ctx, get)
}

func readGuidance(ctx context.Context, get rsiGetter) (bool, error) {
	var status []struct{ GuidanceActive *bool }
	if err := get(ctx, "1337", "/navinterface/guidanceInformation?$fields=guidanceActive", &status); err != nil {
		return false, err
	}
	if len(status) != 1 || status[0].GuidanceActive == nil {
		return false, errors.New("unknown guidance state")
	}
	return *status[0].GuidanceActive, nil
}

func readActiveDestination(ctx context.Context, get rsiGetter) (destination, bool, error) {
	var contexts []struct {
		Name        string
		ActiveRoute *objectRef
	}
	if err := get(ctx, "49501", "/guidance/drivingContexts?$fields=activeRoute&$expand=0", &contexts); err != nil {
		return destination{}, false, err
	}
	var active *objectRef
	car := false
	for _, c := range contexts {
		if c.Name == "car" {
			active = c.ActiveRoute
			car = true
			break
		}
	}
	if !car {
		return destination{}, false, errors.New("no car driving context")
	}
	if active == nil || *active == (objectRef{}) {
		return destination{}, false, errors.New("guidance active without a route")
	}
	path := active.URI
	if path == "" && uuid.MatchString(active.ID) {
		path = "/routing/routes/" + active.ID
	}
	if !routeURI.MatchString(path) {
		return destination{}, false, errors.New("invalid active route reference")
	}
	var route struct{ DestinationLocation location }
	if err := get(ctx, "49503", path+"?$fields=destinationLocation&$expand=1", &route); err != nil {
		return destination{}, false, err
	}
	l := route.DestinationLocation
	if l.Position == "" && placeURI.MatchString(l.URI) {
		if err := get(ctx, "49503", l.URI, &l); err != nil {
			return destination{}, false, err
		}
	}
	parts := strings.Split(strings.TrimSuffix(l.Position, ";"), ";")
	if len(parts) != 2 {
		return destination{}, false, errors.New("missing WGS84 coordinates")
	}
	lat, e1 := strconv.ParseFloat(parts[0], 64)
	lon, e2 := strconv.ParseFloat(parts[1], 64)
	if e1 != nil || e2 != nil || math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || lat == 0 && lon == 0 {
		return destination{}, false, errors.New("invalid WGS84 coordinates")
	}
	name := strings.TrimSpace(l.POIName.Name)
	if name == "" {
		name = strings.TrimSpace(l.Name)
	}
	if name == "" {
		name = "原厂导航目的地"
	}
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	return destination{name, lat, lon}, true, nil
}
func (c *navCache) update(d destination, active bool, err error, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updated = now
	if err != nil {
		c.state = "unknown"
		c.inactiveSamples = 0
		return
	}
	if !active {
		if c.lastGood != (destination{}) {
			c.inactiveSamples++
			if c.inactiveSamples < 2 {
				c.state = "unknown"
				return
			}
			c.id = newNavID()
			c.cancelUntil = now.Add(navCancelTTL)
		}
		c.lastGood = destination{}
		c.state = "idle"
		return
	}
	c.inactiveSamples = 0
	c.cancelUntil = time.Time{}
	if d != c.lastGood || c.id == "" {
		c.lastGood = d
		c.id = newNavID()
	}
	if c.id == "" {
		c.state = "unknown"
		return
	}
	c.state = "active"
}
func newNavID() string {
	var opaque [12]byte
	if _, err := rand.Read(opaque[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(opaque[:])
}
func (c *navCache) poll(ctx context.Context, guidance *guidanceSession) {
	for ctx.Err() == nil {
		var d destination
		active, err := readGuidance(ctx, rsiGet)
		guidance.observe(active, err)
		if active && err == nil {
			d, active, err = readActiveDestination(ctx, rsiGet)
		}
		c.update(d, active, err, time.Now())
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
func (c *navCache) summary(now time.Time) string {
	if c == nil {
		return "disabled"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == "" || now.Sub(c.updated) >= navTTL {
		return "unknown"
	}
	return c.state
}
func (c *navCache) reply(p packet, token string, now time.Time) []byte {
	return c.replyOperation(p, token, now, false)
}

func (c *navCache) replyOperation(p packet, token string, now time.Time, cancelOnly bool) []byte {
	if c == nil || !p.NavSync || p.Version != "1.2" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id == "" || c.id == p.NavSeen || now.Sub(c.updated) >= navTTL {
		return nil
	}
	var body struct {
		Session string `json:"session_id"`
		Seq     int32  `json:"seq"`
		Ts      int64  `json:"ts"`
		ID      string `json:"id"`
		Op      string `json:"op,omitempty"`
		*destination
	}
	body.Session, body.Seq, body.Ts, body.ID = p.Session, *p.Seq, *p.Timestamp, c.id
	switch {
	case c.state == "active" && !cancelOnly:
		body.destination = &c.lastGood
	case c.state == "idle" && p.NavCancel && p.NavSeen != "" && now.Before(c.cancelUntil):
		body.Op = "cancel"
	default:
		return nil
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("id6x-nav-v1\n"))
	mac.Write(payload)
	data, err := json.Marshal(map[string]string{"m": "nav", "v": "1", "payload": base64.StdEncoding.EncodeToString(payload), "mac": fmt.Sprintf("%x", mac.Sum(nil))})
	if err != nil || len(data) > maxPacket {
		return nil
	}
	return data
}
