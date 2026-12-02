package torrent

import (
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/anacrolix/torrent/metainfo"
)

func TestSuperSeedLeaseCooldownReassignsWithoutPeerEvents(t *testing.T) {
	pc, _ := newSuperSeedRequestPeer(t, false, 16)
	tor := pc.t
	cl := tor.cl
	cl.lock()
	tor.conns[pc] = struct{}{}
	tor.maxEstablishedConns = 30
	tor.superSeedingConfig = SuperSeedingConfig{PiecesPerPeer: 1, LeaseTimeout: 100 * time.Millisecond}
	tor.superSeedingState.holders = make(map[pieceIndex]int)
	tor.superSeedingState.timerGen = 1
	pc.superSeedPieces = map[pieceIndex]time.Time{3: time.Now().Add(-time.Second)}
	tor.superSeedingState.assignments[3] = pc
	cl.unlock()
	t.Cleanup(func() {
		cl.lock()
		if timer := tor.superSeedingState.timer; timer != nil {
			timer.Stop()
		}
		tor.superSeeding = false
		cl.unlock()
	})

	tor.superSeedLeaseTimerFired(1)
	cl.lock()
	armed := tor.superSeedingState.timer != nil
	requeued := tor.superSeedingState.available.Contains(3)
	cl.unlock()
	if !armed || !requeued {
		t.Fatalf("cooldown must retain piece and schedule recovery: timer=%v requeued=%v", armed, requeued)
	}
	// No HAVE, interest, or connection event may be needed to restart delivery.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cl.lock()
		reassigned := tor.superSeedingState.assignments[3] == pc
		cl.unlock()
		if reassigned {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("piece was not reassigned after cooldown")
}

func TestSuperSeedRescheduleInvalidatesOldCallback(t *testing.T) {
	pc, _ := newSuperSeedRequestPeer(t, false, 16)
	tor := pc.t
	tor.cl.lock()
	tor.superSeedingState.timerGen = 7
	// Even a reschedule with nothing pending must invalidate an already-fired callback.
	tor.scheduleSuperSeedLeaseTimerLocked(time.Now())
	generation := tor.superSeedingState.timerGen
	tor.cl.unlock()
	if generation == 7 {
		t.Fatal("rescheduling did not invalidate old callback")
	}
	tor.superSeedLeaseTimerFired(7)
}

func TestSuperSeedingStatusConcurrentDomainExit(t *testing.T) {
	cl := newTestingClient(t)
	tor := cl.newTorrentForTesting()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 2000 {
			tor.lockDomain()
			tor.superSeeding = true
			tor.stopSuperSeedingLocked()
			tor.unlockDomain()
		}
	}()
	for range 2000 {
		_ = tor.SuperSeeding()
	}
	wg.Wait()
}

func TestRequestSingleHolderLazyEndgameMap(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		if enabled {
			name = "enabled"
		}
		t.Run(name, func(t *testing.T) {
			cl := newTestingClient(t)
			tor := cl.newTorrentForTesting()
			if err := tor.setInfoUnlocked(&metainfo.Info{
				Name: "lazy-holder", Pieces: make([]byte, metainfo.HashSize),
				PieceLength: 32 << 10, Length: 32 << 10,
			}); err != nil {
				t.Fatal(err)
			}
			cl.config.Endgame.Enabled = enabled
			cl.config.Endgame.DuplicateGrace = 0
			peers := newTestingPeerConns(cl, tor, 2)
			cl.lock()
			defer cl.unlock()
			for _, pc := range peers {
				pc.initMessageWriter()
				pc.wireState.RecvHaveAll()
				pc.wireState.RecvUnchoke()
				pc.PeerMaxRequests = 64
			}
			first, second := peers[0], peers[1]
			if _, err := first.request(0); err != nil {
				t.Fatal(err)
			}
			state := tor.requestState[0]
			if state.holders != nil || !state.hasHolder(first) || state.holderCount() != 1 {
				t.Fatal("single request allocated duplicate holder map or lost ownership")
			}
			if _, ok := state.holderIssuedAt(first); !ok {
				t.Fatal("single-holder deadline missing")
			}
			if enabled {
				if _, err := second.request(0); err != nil {
					t.Fatal(err)
				}
				state = tor.requestState[0]
				if state.holderCount() != 2 || !state.hasHolder(first) || !state.hasHolder(second) {
					t.Fatal("lazy promotion lost a holder")
				}
				first.cancel(0)
				if tor.requestingPeer(0) != second {
					t.Fatal("duplicate was not promoted after cancelling primary")
				}
				second.cancel(0)
			} else {
				first.cancel(0)
			}
			if len(tor.requestState) != 0 {
				t.Fatal("request state leaked after last cancel")
			}
		})
	}
}

func TestRequestWatchdogEmptyQueueCanRearm(t *testing.T) {
	cl := newTestingClient(t)
	cl.config.RequestStallTimeout = time.Hour
	tor := cl.newTorrentForTesting()
	if err := tor.setInfoUnlocked(&metainfo.Info{
		Name: "watchdog-rearm", Pieces: make([]byte, metainfo.HashSize),
		PieceLength: 32 << 10, Length: 32 << 10,
	}); err != nil {
		t.Fatal(err)
	}
	pc := newTestingPeerConns(cl, tor, 1)[0]
	cl.lock()
	defer cl.unlock()
	pc.initRequestStallTimer()
	defer pc.requestStallTimer.Stop()
	pc.wireState.RecvUnchoke()
	for range 2 {
		pc.armRequestStallTimerLocked()
		if pc.requestStallTimer.f.Load() == nil {
			t.Fatal("empty queue permanently stopped watchdog")
		}
		pc.wireState.SentRequest(Request{ChunkSpec: ChunkSpec{Length: 1}})
		pc.requestIndexes().Requests.Add(0)
		tor.requestState[0] = requestState{peer: weak.Make(pc), when: time.Now()}
		pc.armRequestStallTimerLocked()
		if pc.requestStallTimer.f.Load() == nil {
			t.Fatal("refilled queue cannot rearm watchdog")
		}
		pc.wireState.SentCancel(Request{ChunkSpec: ChunkSpec{Length: 1}})
		pc.requestIndexes().Requests.CheckedRemove(0)
		delete(tor.requestState, 0)
	}
}
