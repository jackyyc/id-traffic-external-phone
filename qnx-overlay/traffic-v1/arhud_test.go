package main

import (
	"testing"
	"time"
)

func TestHUDUsesExistingFrameAndLease(t *testing.T) {
	now := time.Now()
	for _, i := range []int{0, 150, redOverflowIndex, greenOffset, greenOverflowIndex, yellowOffset, frameCount - 1} {
		f := hudFrame(view{index: i, lease: 350 * time.Millisecond, generation: 9}, now)
		if f.Index != i || !f.ValidUntil.Equal(now.Add(350*time.Millisecond)) {
			t.Fatal(f)
		}
	}
	for _, v := range []view{{index: -1, lease: time.Second}, {index: 1, lease: 0}, {index: 1, lease: -time.Second}} {
		if f := hudFrame(v, now); f.Index != -1 {
			t.Fatal("stale frame passed", f)
		}
	}
}
