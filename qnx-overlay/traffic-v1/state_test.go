package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

const firstSession = "11111111111111111111111111111111"
const nextSession = "22222222222222222222222222222222"

var phone = netip.MustParseAddrPort("10.173.189.12:52000")

func sample(t *testing.T, version, session, kind string, seq, light, seconds, age int) packet {
	t.Helper()
	fields := map[string]any{"m": kind, "v": version, "tok": "test", "seq": seq, "ts": 1}
	if version == "1.2" {
		fields["session_id"] = session
	}
	if kind == "tl" {
		fields["kt"], fields["st"], fields["red"] = 60073, light, seconds
		if version == "1.2" {
			fields["age_ms"] = age
		}
	}
	raw, _ := json.Marshal(fields)
	p, err := parse(raw, "test")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBoundariesAndWithdrawal(t *testing.T) {
	s := state{}
	start := time.Now()
	for i, c := range []struct{ light, sec, index int }{
		{1, 0, 0}, {1, 99, 99}, {1, 100, 100}, {1, 149, 149}, {1, 150, 150},
		{1, 151, redOverflowIndex}, {1, 200, redOverflowIndex},
		{4, 0, greenOffset}, {4, 99, greenOffset + 99}, {4, 100, greenOverflowIndex}, {-1, 2, -1}, {2, 3, -1}, {4, -1, -1},
	} {
		now := start.Add(time.Duration(i) * time.Millisecond)
		if !s.accept(sample(t, "1.1", "", "tl", i, c.light, c.sec, 0), phone, now) {
			t.Fatal("packet rejected")
		}
		if got := s.current(now).index; got != c.index {
			t.Fatalf("%+v got %d", c, got)
		}
	}
}

func TestGreenExpiresIntoFourSecondYellow(t *testing.T) {
	timeZero := time.Now()
	for _, lightReport := range []int{0, greenLight, yellowLight} {
		s := state{yellow: true}
		// The green packet had spent 4 seconds in the phone queue. Its last
		// second is fresh, and yellow ends four seconds after green runs out.
		s.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, 5, 4000), phone, timeZero)
		for _, tc := range []struct {
			at    time.Duration
			index int
		}{
			{0, greenOffset + 1}, {time.Second, greenOffset},
			{time.Second + greenZeroHold, yellowOffset + 3}, {2 * time.Second, yellowOffset + 2},
			{3 * time.Second, yellowOffset + 1}, {4 * time.Second, yellowOffset},
			{5*time.Second - time.Millisecond, yellowOffset}, {5 * time.Second, yellowOffset},
			{5*time.Second + yellowEndHold, -1},
		} {
			now := timeZero.Add(tc.at)
			if (tc.at == 3*time.Second || tc.at == 5*time.Second) && lightReport != 0 {
				s.accept(sample(t, "1.2", firstSession, "tl", int(tc.at/time.Second), lightReport, 0, 0), phone, now)
			}
			if got := s.current(now); got.index != tc.index {
				t.Fatalf("report=%d at %v: %+v, want frame %d", lightReport, tc.at, got, tc.index)
			}
		}
	}
}

func TestInferredYellowExpiresWithPhoneLink(t *testing.T) {
	start := time.Now()
	s := state{yellow: true}
	s.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, 5, 0), phone, start)
	if v := s.current(start.Add(5500 * time.Millisecond)); v.index != greenOffset ||
		v.lease != 500*time.Millisecond {
		t.Fatalf("yellow lease extends beyond the phone link: %+v", v)
	}
	if v := s.current(start.Add(linkTTL)); v.index != -1 {
		t.Fatalf("disconnected phone leaves yellow visible: %+v", v)
	}
	s.accept(sample(t, "1.2", firstSession, "hb", 2, 0, 0, 0), phone, start.Add(7*time.Second))
	if v := s.current(start.Add(7 * time.Second)); v.index != -1 {
		t.Fatalf("reconnecting heartbeat resurrected the expired card: %+v", v)
	}

	online := state{yellow: true}
	online.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, 5, 0), phone, start)
	online.accept(sample(t, "1.2", firstSession, "hb", 2, 0, 0, 0), phone, start.Add(4*time.Second))
	if v := online.current(start.Add(8500 * time.Millisecond)); v.index != yellowOffset ||
		v.lease != 500*time.Millisecond+yellowEndHold {
		t.Fatalf("connected phone lost the four-second yellow phase: %+v", v)
	}
	if v := online.current(start.Add(9*time.Second + yellowEndHold)); v.index != -1 {
		t.Fatalf("yellow did not withdraw at zero: %+v", v)
	}
}

func TestCapturedYellowTransition(t *testing.T) {
	start := time.Now()
	type step struct {
		delay   time.Duration
		seconds int
		keep    bool
	}
	for _, test := range []struct {
		name      string
		lastGreen int
		packets   []step
	}{
		{"captured sequence", 0, []step{
			{1001 * time.Millisecond, 2, true}, {2002 * time.Millisecond, 1, true}, {3004 * time.Millisecond, 0, true},
		}},
		{"missed first transition", 1, []step{
			{3 * time.Second, 1, true}, {4 * time.Second, 0, true},
		}},
		{"unqualified zero clears", 0, []step{
			{time.Second, 0, false},
		}},
		{"green did not expire", 5, []step{
			{time.Second, 2, false},
		}},
		{"mistimed marker clears", 0, []step{
			{3 * time.Second, 2, false},
		}},
		{"no refresh after deadline", 0, []step{
			{time.Second, 2, true}, {4 * time.Second, 0, false},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := state{yellow: true}
			s.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, test.lastGreen, 0), phone, start)
			ends := start.Add(time.Duration(test.lastGreen) * time.Second).Add(yellowDuration)
			for i, packet := range test.packets {
				now := start.Add(packet.delay)
				s.accept(sample(t, "1.2", firstSession, "tl", i+2, -1, packet.seconds, 0), phone, now)
				index := s.current(now).index
				want := -1
				if packet.keep {
					want = yellowOffset + secondsLeft(ends, now) - 1
				}
				if index != want {
					t.Fatalf("offset %v: frame %d, want %d", packet.delay, index, want)
				}
			}
			if v := s.current(ends.Add(yellowEndHold)); v.index != -1 {
				t.Fatalf("yellow survived its original deadline: %+v", v)
			}
		})
	}
}

func TestYellowYieldsToFreshPackets(t *testing.T) {
	start := time.Now()
	for _, tc := range []struct {
		light int
		want  int
	}{
		{redLight, 8},
		{-1, -1},
	} {
		s := state{yellow: true}
		s.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, 1, 0), phone, start)
		now := start.Add(2 * time.Second)
		if v := s.current(now); v.index != yellowOffset+2 {
			t.Fatal(v)
		}
		s.accept(sample(t, "1.2", firstSession, "tl", 2, tc.light, 8, 0), phone, now)
		if v := s.current(now); v.index != tc.want {
			t.Fatal(v)
		}
	}

	activeRed := state{yellow: true}
	activeRed.accept(sample(t, "1.2", firstSession, "tl", 1, redLight, 8, 0), phone, start)
	now := start.Add(time.Second)
	activeRed.accept(sample(t, "1.2", firstSession, "tl", 2, yellowLight, 3, 0), phone, now)
	if v := activeRed.current(now); v.index != 7 {
		t.Fatalf("yellow report took over fresh red: %+v", v)
	}

	s := state{yellow: true}
	s.accept(sample(t, "1.2", firstSession, "tl", 1, greenLight, 6, 0), phone, start)
	for _, elapsed := range []time.Duration{5 * time.Second, 6 * time.Second, 8 * time.Second} {
		if v := s.current(start.Add(elapsed)); v.index != -1 {
			t.Fatalf("expired green produced a frame at %v: %+v", elapsed, v)
		}
	}

	s.accept(sample(t, "1.2", firstSession, "tl", 2, redLight, 8, 0), phone, start.Add(10*time.Second))
	if v := s.current(start.Add(10 * time.Second)); v.index != 8 {
		t.Fatalf("red did not resume after hiding: %+v", v)
	}
}

func TestRedZeroDoesNotStartYellow(t *testing.T) {
	start := time.Now()
	s := state{yellow: true}
	s.accept(sample(t, "1.2", firstSession, "tl", 1, redLight, 1, 0), phone, start)
	if v := s.current(start.Add(time.Second)); v.index != 0 {
		t.Fatalf("red at zero advanced to another light: %+v", v)
	}
	if v := s.current(start.Add(lightTTL)); v.index != -1 {
		t.Fatalf("expired red left a card visible: %+v", v)
	}
	s.accept(sample(t, "1.2", firstSession, "tl", 2, greenLight, 12, 0), phone, start.Add(lightTTL))
	if v := s.current(start.Add(lightTTL)); v.index != greenOffset+12 {
		t.Fatalf("red to green did not apply the new packet: %+v", v)
	}
}

func TestFreshnessAndSession(t *testing.T) {
	s := state{}
	now := time.Now()
	s.accept(sample(t, "1.2", firstSession, "tl", 15, 4, 101, 1800), phone, now)
	if v := s.current(now.Add(250 * time.Millisecond)); v.index != greenOffset+99 || v.lease != 2950*time.Millisecond {
		t.Fatal(v)
	}
	if s.accept(sample(t, "1.2", firstSession, "tl", 14, 1, 5, 0), phone, now.Add(time.Second)) {
		t.Fatal("reordered old packet accepted")
	}
	s.accept(sample(t, "1.2", firstSession, "hb", 16, 0, 0, 0), phone, now.Add(3*time.Second))
	if v := s.current(now.Add(3200 * time.Millisecond)); v.index != -1 {
		t.Fatal("heartbeat refreshed lamp", v)
	}
	if online, fresh := s.inputStatus(now.Add(3200 * time.Millisecond)); !online || fresh {
		t.Fatal("source freshness does not match its age")
	}
	if s.accept(sample(t, "1.2", firstSession, "tl", 17, 4, 5, 0), netip.MustParseAddrPort("10.173.189.13:60000"), now.Add(4*time.Second)) {
		t.Fatal("foreign peer took over")
	}
	newPort := netip.MustParseAddrPort("10.173.189.12:53000")
	if !s.accept(sample(t, "1.2", nextSession, "hb", 1, 0, 0, 0), newPort, now.Add(4*time.Second)) {
		t.Fatal("restart rejected")
	}
	if s.current(now.Add(4*time.Second)).index != -1 {
		t.Fatal("restart resurrected earlier frame")
	}
	if s.accept(sample(t, "1.2", firstSession, "tl", 18, 4, 5, 0), phone, now.Add(11*time.Second)) {
		t.Fatal("retired session resurrected")
	}
	s.accept(sample(t, "1.2", nextSession, "tl", 2, 4, 14, 5000), newPort, now.Add(11*time.Second))
	if s.current(now.Add(11*time.Second)).index != -1 {
		t.Fatal("aged packet displayed")
	}
}

func TestBadPackets(t *testing.T) {
	good := `{"m":"tl","v":"1.1","tok":"test","seq":1,"ts":1,"kt":60073,"st":1,"red":0}`
	for _, bad := range []string{
		good + "{}", strings.Replace(good, `"red":0`, `"red":true`, 1),
		strings.Replace(good, `"red":0`, `"red":0,"red":1`, 1),
		strings.Replace(good, `"v":"1.1"`, `"v":"1.2"`, 1),
		strings.Replace(good, `"tok":"test"`, `"tok":"other"`, 1),
		good + strings.Repeat(" ", maxPacket),
	} {
		if _, err := parse([]byte(bad), "test"); err == nil {
			t.Fatal("malformed packet accepted")
		}
	}
}

func TestOriginalLongLog(t *testing.T) {
	path := os.Getenv("TRAFFIC_LONG_LOG")
	if path == "" {
		t.Skip("TRAFFIC_LONG_LOG not supplied")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 2*1024*1024)
	baseline := time.Now()
	s := state{}
	withYellow := state{yellow: true}
	totals := map[int]int{}
	var heldYellow, seamlessRed, confirmedWithdrawal int
	var zeroAt time.Time
	var first int64
	var count int
	var now time.Time
	for scan.Scan() {
		var row struct {
			Key  int
			E    int64
			Type string
			TL   struct{ St, Red int }
		}
		if err = json.Unmarshal(scan.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if row.Type != "bc" || row.Key != 60073 {
			continue
		}
		if first == 0 {
			first = row.E
		}
		now = baseline.Add(time.Duration(row.E-first) * time.Millisecond)
		count++
		totals[row.TL.St]++
		if !zeroAt.IsZero() && now.Sub(zeroAt) >= 3900*time.Millisecond && now.Sub(zeroAt) < 4100*time.Millisecond {
			// The last yellow frame must still be leased immediately
			// before a late red, or the final explicit off in the capture.
			before := withYellow.current(now)
			if before.index != yellowOffset {
				t.Fatalf("transition %d blanked before its next packet: %+v", count, before)
			}
			if row.TL.St == redLight {
				seamlessRed++
			} else if row.TL.St == -1 && row.TL.Red == 0 {
				confirmedWithdrawal++
			}
			zeroAt = time.Time{}
		}
		p := sample(t, "1.1", "", "tl", count, row.TL.St, row.TL.Red, 0)
		if !s.accept(p, phone, now) {
			t.Fatalf("replay packet %d dropped", count)
		}
		if !withYellow.accept(p, phone, now) {
			t.Fatalf("yellow-enabled replay packet %d dropped", count)
		}
		if row.TL.St == greenLight && row.TL.Red == 0 {
			zeroAt = now
			zero := withYellow.current(now)
			next := withYellow.current(now.Add(greenZeroHold + 20*time.Millisecond))
			if zero.index != greenOffset || next.index < yellowOffset || zero.generation != next.generation ||
				zero.lease < greenZeroHold+250*time.Millisecond {
				t.Fatalf("record %d green-to-yellow is not continuous: %+v -> %+v", count, zero, next)
			}
		}
		if frame := withYellow.current(now).index; row.TL.St == -1 && frame != -1 {
			if frame < yellowOffset || row.TL.Red > 2 || row.TL.Red < 0 {
				t.Fatalf("unrecognized off packet %d kept frame %d", count, frame)
			}
			heldYellow++
		}
		sec := row.TL.Red
		want := -1
		switch row.TL.St {
		case redLight:
			if sec > redOverflowIndex {
				sec = redOverflowIndex
			}
			want = sec
		case greenLight:
			if sec > 100 {
				sec = 100
			}
			want = greenOffset + sec
		}
		if got := s.current(now).index; got != want {
			t.Fatal(fmt.Sprintf("record %d: %d != %d", count, got, want))
		}
	}
	if err = scan.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 971 || totals[1] != 438 || totals[4] != 273 || totals[-1] != 260 || heldYellow != 27 {
		t.Fatalf("raw counts %v, preserved transition packets %d", totals, heldYellow)
	}
	if seamlessRed != 8 || confirmedWithdrawal != 1 {
		t.Fatalf("capture transition regression: %d red, %d explicit off", seamlessRed, confirmedWithdrawal)
	}
	if s.current(now.Add(6*time.Second)).index != -1 {
		t.Fatal("end of replay remains visible")
	}
}
