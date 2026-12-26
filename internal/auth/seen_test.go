package auth

import (
	"testing"
	"time"
)

func TestSeenThrottle(t *testing.T) {
	var th seenThrottle
	start := time.Unix(1_000_000, 0)
	if !th.allow(1, start) || !th.allow(2, start) {
		t.Fatal("first sighting of a user is not recorded")
	}
	if th.allow(1, start.Add(seenInterval-time.Second)) {
		t.Fatal("recorded again inside the interval")
	}
	if !th.allow(1, start.Add(seenInterval)) {
		t.Fatal("not recorded after the interval")
	}
}

func TestSeenThrottlePrunesStaleEntries(t *testing.T) {
	var th seenThrottle
	start := time.Unix(1_000_000, 0)
	for id := range int64(seenLimit) {
		th.allow(id, start)
	}
	th.allow(seenLimit, start.Add(seenInterval))
	if len(th.last) != 1 {
		t.Fatalf("%d entries left, want only the fresh one", len(th.last))
	}
}
