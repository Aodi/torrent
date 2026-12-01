package torrent

import (
	"fmt"
	"math"
	"sort"
	"testing"
	"time"
)

func swarmPercentile(times []time.Duration, q float64, expected int) *float64 {
	if len(times) != expected || expected == 0 {
		return nil
	}
	v := percentileDuration(times, q).Seconds()
	return &v
}

func swarmDurationStd(times []time.Duration) float64 {
	if len(times) == 0 {
		return 0
	}
	var sum, variance float64
	for _, v := range times {
		sum += v.Seconds()
	}
	mean := sum / float64(len(times))
	for _, v := range times {
		variance += math.Pow(v.Seconds()-mean, 2)
	}
	return math.Sqrt(variance / float64(len(times)))
}

// One shared cutoff bounds all observers. A failed peer remains in the result denominator.
func collectSwarmCompletion(seeds, torrents []*Torrent, pieces int, start time.Time, timeout time.Duration) (
	completion []swarmCompletionEvent, coverage []swarmCoverageSample, failures []string,
) {
	events := make(chan swarmCompletionEvent, len(torrents))
	done := make(chan struct{})
	defer close(done)
	for i, t := range torrents {
		go func() {
			select {
			case <-t.Complete().On():
				stats := t.Stats()
				events <- swarmCompletionEvent{i, time.Since(start), stats.BytesWrittenData.Int64()}
			case <-done:
			}
		}()
	}
	deadline := time.NewTimer(max(0, time.Until(start.Add(timeout))))
	defer deadline.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	seen := make([]bool, len(torrents))
	sample := func() {
		s := observeSwarmCoverage(torrents, pieces, start, len(completion))
		for _, seed := range seeds {
			stats := seed.Stats()
			s.SeedUploadBytes += stats.BytesWrittenData.Int64()
		}
		for _, t := range torrents {
			stats := t.Stats()
			s.LeecherUploadBytes += stats.BytesWrittenData.Int64()
			s.UsefulBytes += stats.BytesReadUsefulData.Int64()
			t.cl.rLock()
			for i := range t.pieces {
				p := t.piece(i)
				if !p.completion().Complete && p.numDirtyChunks() > 0 {
					s.PartialPieces++
					s.PartialBytes += int64(p.numDirtyBytes())
				}
				if t.hashingPiece(i) {
					s.HashingPieces++
				}
				if p.queuedForHash() {
					s.QueuedHashPieces++
				}
			}
			for p := range t.conns {
				if p.wireState != nil {
					s.Requests += p.wireState.NumRequests()
				}
			}
			t.cl.rUnlock()
		}
		coverage = append(coverage, s)
	}
	sample()
	for len(completion) < len(torrents) {
		select {
		case e := <-events:
			if !seen[e.LeecherIndex] {
				seen[e.LeecherIndex] = true
				completion = append(completion, e)
			}
		case <-ticker.C:
			sample()
		case <-deadline.C:
			for i, t := range torrents {
				if !seen[i] {
					failures = append(failures, fmt.Sprintf("leecher %d timeout: completed=%d/%d %s",
						i, t.BytesCompleted(), t.Length(), swarmTorrentDiagnostic(t)))
				}
			}
			sample()
			sort.Slice(completion, func(i, j int) bool { return completion[i].Duration < completion[j].Duration })
			return
		}
	}
	sample()
	sort.Slice(completion, func(i, j int) bool { return completion[i].Duration < completion[j].Duration })
	return
}

func TestSwarmObservationTimeout(t *testing.T) {
	s := swarmScenarioForProfile(t, swarmProfileSynthetic)
	f := newSwarmFixture(t, s)
	c := newSwarmClient(t, t.TempDir(), false, s, 2)
	defer c.Close()
	tor := addSwarmTorrent(t, c, f, false)
	events, samples, failures := collectSwarmCompletion(nil, []*Torrent{tor}, s.Pieces, time.Now(), 20*time.Millisecond)
	if len(events) != 0 || len(failures) != 1 || len(samples) < 2 {
		t.Fatalf("events=%v samples=%d failures=%v", events, len(samples), failures)
	}
	if swarmPercentile(nil, 1, 1) != nil {
		t.Fatal("timeout must not have a complete-swarm percentile")
	}
}
