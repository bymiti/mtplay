package ws

import (
	"testing"
	"time"
)

func TestBucketRefill(t *testing.T) {
	b := newBucket(RateLimit{Rate: 2, Burst: 1})
	t0 := time.Unix(0, 0)
	if !b.allow(t0) {
		t.Fatal("first message refused")
	}
	if b.allow(t0.Add(499 * time.Millisecond)) {
		t.Fatal("allowed before a token refilled")
	}
	if !b.allow(t0.Add(1000 * time.Millisecond)) {
		t.Fatal("refused after a token refilled")
	}
	// Idle time never grows the bucket past its burst.
	later := t0.Add(time.Hour)
	if !b.allow(later) || b.allow(later) {
		t.Fatal("bucket held more than its burst")
	}
}

func TestBucketNoLimit(t *testing.T) {
	b := newBucket(RateLimit{})
	for i := 0; i < 1000; i++ {
		if !b.allow(time.Unix(0, 0)) {
			t.Fatal("zero rate must not limit")
		}
	}
}
