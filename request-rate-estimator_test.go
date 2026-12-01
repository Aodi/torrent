package torrent

import (
	"testing"
	"time"
)

func TestRequestRateEstimatorRecentRate(t *testing.T) {
	var estimator requestRateEstimator
	start := time.Unix(1000, 0)
	estimator.add(16<<10, start)
	estimator.add(16<<10, start.Add(time.Second))

	if got := estimator.recentRate(start.Add(2 * time.Second)); got != 16<<10 {
		t.Fatalf("recent rate = %v, want %v", got, 16<<10)
	}
	estimator.add(64<<10, start.Add(10*time.Second))
	if got := estimator.recentRate(start.Add(11 * time.Second)); got != 64<<10 {
		t.Fatalf("old buckets affected recent rate: %v", got)
	}
}

func TestRequestRateEstimatorFallsBackToPeakAfterIdle(t *testing.T) {
	var estimator requestRateEstimator
	start := time.Unix(1000, 0)
	estimator.add(100<<10, start)

	if got := estimator.effectiveRate(start.Add(10*time.Second), 25<<10); got != 25<<10 {
		t.Fatalf("recent idle rate = %v, want swarm fallback %v", got, 25<<10)
	}
	if got := estimator.effectiveRate(start.Add(31*time.Second), 25<<10); got != 100<<10 {
		t.Fatalf("long-idle rate = %v, want peak %v", got, 100<<10)
	}
}

func TestRequestQueueTimeFromRate(t *testing.T) {
	got, ok := requestQueueTime(64<<10, 16<<10, 32<<10)
	if !ok || got != 2500*time.Millisecond {
		t.Fatalf("queue time = %v, %v; want 2.5s, true", got, ok)
	}
	if _, ok := requestQueueTime(1, 1, 0); ok {
		t.Fatal("zero rate produced a known queue time")
	}
}

func TestRequestQueueTimesPreferLowerEstimatedDelay(t *testing.T) {
	now := time.Now()
	fast := new(PeerConn)
	slow := new(PeerConn)
	fast.outstandingRequestBytes = 64 << 10
	slow.outstandingRequestBytes = 64 << 10
	fast.requestRate.add(64<<10, now.Add(-time.Second))
	slow.requestRate.add(16<<10, now.Add(-time.Second))
	tor := &Torrent{conns: map[*PeerConn]struct{}{fast: {}, slow: {}}}

	queueTimes := tor.requestQueueTimes(now)
	fastQueue, fastKnown := queueTimes[fast]
	slowQueue, slowKnown := queueTimes[slow]
	if !fastKnown || !slowKnown {
		t.Fatalf("missing queue estimates: fast=%v slow=%v", fastKnown, slowKnown)
	}
	if fastQueue >= slowQueue {
		t.Fatalf("fast queue time %v is not below slow queue time %v", fastQueue, slowQueue)
	}
}
