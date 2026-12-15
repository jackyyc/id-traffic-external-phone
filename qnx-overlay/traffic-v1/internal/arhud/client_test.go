package arhud

import (
	"testing"
	"time"
)

func TestSelectedKeepsDeadline(t *testing.T) {
	now := time.Unix(10, 0)
	for i := 0; i < 257; i++ {
		key, ttl, e := selected(Frame{i, now.Add(450 * time.Millisecond)}, now)
		if e != nil || key != uint64(i+1) || ttl != 450 {
			t.Fatalf("frame %d: %d %d %v", i, key, ttl, e)
		}
	}
	key, ttl, e := selected(Frame{1, now.Add(10 * time.Second)}, now)
	if e != nil || key != 2 || ttl != 1000 {
		t.Fatal(key, ttl, e)
	}
	for _, f := range []Frame{{-1, now.Add(time.Second)}, {0, now}, {256, now.Add(-time.Second)}} {
		key, ttl, e = selected(f, now)
		if e != nil || key != 0 || ttl != 0 {
			t.Fatal(f, key, ttl, e)
		}
	}
	for _, i := range []int{-2, 257} {
		if _, _, e := selected(Frame{i, now.Add(time.Second)}, now); e == nil {
			t.Fatal("accepted invalid frame", i)
		}
	}
	_, ttl, _ = selected(Frame{5, now.Add(450 * time.Millisecond)}, now.Add(300*time.Millisecond))
	if ttl != 150 {
		t.Fatal("latency renewed source freshness", ttl)
	}
}
func TestOrdinaryRefusesDiagnosticAndForeignInstance(t *testing.T) {
	good := [32]uint64{1, 42}
	good[11] = 1
	if e := ordinary(good, 42); e != nil {
		t.Fatal(e)
	}
	for _, i := range []int{3, 7, 10, 14, 15, 17, 18} {
		bad := good
		bad[i] = 1
		if ordinary(bad, 42) == nil {
			t.Fatal("accepted unsafe field", i)
		}
	}
	if ordinary(good, 43) == nil {
		t.Fatal("accepted foreign instance")
	}
	good[11] = 0
	if ordinary(good, 42) == nil {
		t.Fatal("accepted idle owner")
	}
}
func TestProcessStartUsesFinalParenthesis(t *testing.T) {
	raw := []byte("42 (AR (Creator)) S 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 12345 0")
	got, e := processStart(raw)
	if e != nil || got != "12345" {
		t.Fatal(got, e)
	}
	if _, e = processStart([]byte("broken")); e == nil {
		t.Fatal("invalid proc stat accepted")
	}
}

func TestMotionUnknownAndMovingWithdraw(t *testing.T) {
	if !isStanding([]byte("status:200\n{\"status\":\"ok\",\"data\":[{\"vehicleIsStandingStill\":true}]}")) {
		t.Fatal("stationary response rejected")
	}
	for _, s := range []string{`{}`, `{"status":"ok","data":[]}`, `{"status":"ok","data":[{}]}`, `{"status":"error","data":[{"vehicleIsStandingStill":true}]}`, `{"status":"ok","data":[{"vehicleIsStandingStill":false}]}`, `broken`} {
		if isStanding([]byte(s)) {
			t.Fatal("unknown or moving vehicle accepted", s)
		}
	}
}
