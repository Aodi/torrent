package torrent

import (
	"math"
	"time"
)

const (
	requestRateWindowSeconds = 8
	requestRateIdleFallback  = 30 * time.Second
)

type requestRateBucket struct {
	second int64
	bytes  int64
}

type requestRateEstimator struct {
	buckets    [requestRateWindowSeconds]requestRateBucket
	lastSample time.Time
	peakRate   float64
}

func (me *requestRateEstimator) add(bytes int64, now time.Time) {
	if bytes <= 0 {
		return
	}
	second := now.Unix()
	bucket := &me.buckets[int(second%requestRateWindowSeconds)]
	if bucket.second != second {
		bucket.second = second
		bucket.bytes = 0
	}
	bucket.bytes += bytes
	if rate := float64(bucket.bytes); rate > me.peakRate {
		me.peakRate = rate
	}
	me.lastSample = now
}

func (me *requestRateEstimator) recentRate(now time.Time) float64 {
	nowSecond := now.Unix()
	var (
		totalBytes int64
		oldest     int64
		found      bool
	)
	for _, bucket := range me.buckets {
		if bucket.second == 0 || bucket.bytes == 0 {
			continue
		}
		age := nowSecond - bucket.second
		if age < 0 || age >= requestRateWindowSeconds {
			continue
		}
		totalBytes += bucket.bytes
		if !found || bucket.second < oldest {
			oldest = bucket.second
			found = true
		}
	}
	if !found {
		return 0
	}
	windowSeconds := max(int64(1), nowSecond-oldest)
	return float64(totalBytes) / float64(windowSeconds)
}

func (me *requestRateEstimator) effectiveRate(now time.Time, fallback float64) float64 {
	if rate := me.recentRate(now); rate > 0 {
		return rate
	}
	if !me.lastSample.IsZero() && now.Sub(me.lastSample) > requestRateIdleFallback && me.peakRate > 0 {
		return me.peakRate
	}
	if fallback > 0 {
		return fallback
	}
	return 0
}

func requestQueueTime(outstandingBytes, extraBytes int64, rate float64) (time.Duration, bool) {
	if rate <= 0 {
		return 0, false
	}
	bytes := outstandingBytes + extraBytes
	if bytes <= 0 {
		return 0, true
	}
	nanos := float64(bytes) / rate * float64(time.Second)
	if nanos >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64), true
	}
	return time.Duration(nanos), true
}

func (p *PeerConn) requestQueueTime(extraBytes int64) (time.Duration, bool) {
	now := time.Now()
	fallback := p.t.averageRecentPeerRequestRate(now)
	rate := p.requestRate.effectiveRate(now, fallback)
	return requestQueueTime(p.outstandingRequestBytes, extraBytes, rate)
}

func (t *Torrent) averageRecentPeerRequestRate(now time.Time) float64 {
	var (
		total float64
		count int
	)
	for peer := range t.conns {
		rate := peer.requestRate.recentRate(now)
		if rate <= 0 {
			continue
		}
		total += rate
		count++
	}
	if count == 0 {
		return 0
	}
	return total / float64(count)
}

func (t *Torrent) requestQueueTimes(now time.Time) map[*PeerConn]time.Duration {
	fallback := t.averageRecentPeerRequestRate(now)
	ret := make(map[*PeerConn]time.Duration, len(t.conns))
	for peer := range t.conns {
		rate := peer.requestRate.effectiveRate(now, fallback)
		if queueTime, ok := requestQueueTime(peer.outstandingRequestBytes, 0, rate); ok {
			ret[peer] = queueTime
		}
	}
	return ret
}
