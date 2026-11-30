package torrent

import (
	"bytes"
	"os"
	"testing"
	"time"

	peerWire "github.com/anacrolix/torrent/internal/peer-wire"
	"github.com/anacrolix/torrent/metainfo"
	pp "github.com/anacrolix/torrent/peer_protocol"
)

func TestSuperSeedAvailablePiecesAreUnique(t *testing.T) {
	var state superSeedingState
	state.available.AddRange(0, 3)
	state.assignments = make(map[pieceIndex]*PeerConn)
	state.holders = make(map[pieceIndex]int)
	first, ok := state.takeAvailable()
	if !ok {
		t.Fatal("expected first piece")
	}
	second, ok := state.takeAvailable()
	if !ok {
		t.Fatal("expected second piece")
	}
	if first == second {
		t.Fatalf("allocator returned duplicate pieces: %d and %d", first, second)
	}
	if _, ok := state.takeAvailable(); !ok {
		t.Fatal("expected third piece")
	}
	if _, ok := state.takeAvailable(); ok || !state.available.IsEmpty() {
		t.Fatal("expected all unique available pieces to be consumed")
	}
}

func TestSuperSeedPieceGainGloballyReleasesAssignment(t *testing.T) {
	conn := &PeerConn{
		superSeedPieces: map[pieceIndex]time.Time{2: time.Now()},
	}
	tor := &Torrent{
		superSeeding: true,
		superSeedingState: superSeedingState{
			assignments: map[pieceIndex]*PeerConn{2: conn},
			holders:     make(map[pieceIndex]int),
		},
	}
	tor.superSeedingState.available.Add(3)
	tor.superSeedPieceGainedLocked(2)
	if tor.superSeedingState.assignments[2] != nil {
		t.Fatal("piece assignment was not globally released")
	}
	if _, ok := conn.superSeedPieces[2]; ok {
		t.Fatal("peer retained a released assignment")
	}
	if tor.superSeedingState.holders[2] != 1 {
		t.Fatalf("unexpected holder count: %d", tor.superSeedingState.holders[2])
	}
	if tor.superSeedingState.available.Contains(2) {
		t.Fatal("a piece held by a peer must not return to the available set")
	}
}

func TestSuperSeedDisconnectedPeerAssignmentsReturnToPool(t *testing.T) {
	conn := &PeerConn{
		superSeedPieces: map[pieceIndex]time.Time{7: time.Now()},
	}
	tor := &Torrent{
		superSeeding: true,
		superSeedingState: superSeedingState{
			assignments: map[pieceIndex]*PeerConn{7: conn},
			holders:     make(map[pieceIndex]int),
		},
	}
	tor.releaseSuperSeedPeerAssignmentsLocked(conn, true)
	if tor.superSeedingState.assignments[7] != nil {
		t.Fatal("disconnected peer assignment was not removed")
	}
	if !tor.superSeedingState.available.Contains(7) {
		t.Fatal("undelivered assignment was not returned to the available set")
	}
}

func TestSuperSeedPeerOrderPrefersInterestedAndUnblockedPeers(t *testing.T) {
	now := time.Now()
	blockedInterested := &PeerConn{
		wireState:                  new(peerWire.State),
		superSeedLeaseBlockedUntil: now.Add(time.Minute),
	}
	blockedInterested.PeerID[0] = 1
	blockedInterested.wireState.RecvInterested(true)
	interested := &PeerConn{wireState: new(peerWire.State)}
	interested.PeerID[0] = 2
	interested.wireState.RecvInterested(true)
	notInterested := &PeerConn{wireState: new(peerWire.State)}
	notInterested.PeerID[0] = 3
	tor := &Torrent{conns: map[*PeerConn]struct{}{
		blockedInterested: {},
		interested:        {},
		notInterested:     {},
	}}
	got := tor.superSeedPeerOrderLocked(now)
	if len(got) != 3 || got[0] != interested || got[2] != notInterested {
		t.Fatalf("unexpected peer priority: %#v", got)
	}
}

func TestSuperSeedBootstrapTargetUsesConnectionLimit(t *testing.T) {
	tor := &Torrent{
		_numPieces:          512,
		maxEstablishedConns: 30,
		superSeedingConfig:  DefaultSuperSeedingConfig(),
	}
	if got := tor.superSeedBootstrapTargetLocked(); got != 60 {
		t.Fatalf("unexpected bootstrap target: %d", got)
	}
	tor._numPieces = 16
	if got := tor.superSeedBootstrapTargetLocked(); got != 16 {
		t.Fatalf("bootstrap target must not exceed piece count: %d", got)
	}
}

func newSuperSeedRequestPeer(t *testing.T, fast bool, pieces int) (*PeerConn, Request) {
	t.Helper()
	cl := newTestingClient(t)
	pc := cl.newConnection(nil, newConnectionOpts{network: "test"})
	tor := cl.newTorrentForTesting()
	info := &metainfo.Info{
		Name:        "super-seeding-test",
		Pieces:      make([]byte, metainfo.HashSize*pieces),
		PieceLength: 1,
		Length:      int64(pieces),
	}
	if err := tor.setInfoUnlocked(info); err != nil {
		t.Fatal(err)
	}
	pc.setTorrent(tor)
	var ext pp.PeerExtensionBits
	if fast {
		ext = pp.NewPeerExtensionBytes(pp.ExtensionBitFast)
	}
	pc.testHandshook(cl, ext, PeerID{})
	pc.wireState.SentUnchoke()
	pc.initMessageWriter()
	tor.superSeeding = true
	tor.superSeedingState.assignments = make(map[pieceIndex]*PeerConn)
	return pc, Request{ChunkSpec: ChunkSpec{Length: 1}}
}

func TestSuperSeedRejectsUnassignedRequestByProtocol(t *testing.T) {
	for _, fast := range []bool{false, true} {
		name := "non-fast"
		if fast {
			name = "fast"
		}
		t.Run(name, func(t *testing.T) {
			pc, req := newSuperSeedRequestPeer(t, fast, 1)
			if err := pc.onReadRequest(req, false); err != nil {
				t.Fatal(err)
			}
			want := pp.Message{Type: pp.Choke}
			if fast {
				want = req.ToMsg(pp.Reject)
			}
			if got := pc.messageWriter.writeBuffer.Bytes(); !bytes.Equal(got, want.MustMarshalBinary()) {
				t.Fatalf("unexpected rejection message: %x", got)
			}
			if pc.wireState.HavePeerRequest(req) {
				t.Fatal("rejected request must not be recorded as outstanding")
			}
		})
	}
}

func TestSuperSeedHaveDrainIsBatched(t *testing.T) {
	pc, _ := newSuperSeedRequestPeer(t, false, 512)
	pc.superSeedPendingHaves.AddRange(0, 512)
	pc.fillSuperSeedPendingHaves()
	if pc.messageWriter.writeBuffer.Len() == 0 {
		t.Fatal("expected a batch of Have messages")
	}
	if remaining := pc.superSeedPendingHaves.GetCardinality(); remaining != 512-256 {
		t.Fatalf("unexpected remaining Have count: %d", remaining)
	}
}

func TestSuperSeedExitDoesNotBurstHaves(t *testing.T) {
	for _, fast := range []bool{false, true} {
		name := "non-fast"
		if fast {
			name = "fast"
		}
		t.Run(name, func(t *testing.T) {
			pc, _ := newSuperSeedRequestPeer(t, fast, 512)
			tor := pc.t
			tor.conns[pc] = struct{}{}
			tor._completedPieces.AddRange(0, 512)
			tor.superSeedingConfig = DefaultSuperSeedingConfig()
			tor.stopSuperSeedingLocked()
			if fast {
				want := pp.Message{Type: pp.HaveAll}.MustMarshalBinary()
				if got := pc.messageWriter.writeBuffer.Bytes(); !bytes.Equal(got, want) {
					t.Fatalf("expected one HaveAll, got %x", got)
				}
				return
			}
			if got := pc.messageWriter.writeBuffer.Len(); got != 0 {
				t.Fatalf("non-fast exit queued a Have burst: %d bytes", got)
			}
			if got := pc.superSeedPendingHaves.GetCardinality(); got != 512 {
				t.Fatalf("expected deferred Have queue, got %d", got)
			}
		})
	}
}

func TestSuperSeedLeaseExpiryReturnsPiece(t *testing.T) {
	conn := &PeerConn{superSeedPieces: map[pieceIndex]time.Time{3: time.Now().Add(-time.Minute)}}
	tor := &Torrent{
		cl:                 newTestingClient(t),
		_numPieces:         4,
		superSeeding:       true,
		superSeedingConfig: SuperSeedingConfig{PiecesPerPeer: 2, LeaseTimeout: time.Second},
		superSeedingState: superSeedingState{
			assignments: map[pieceIndex]*PeerConn{3: conn},
			holders:     make(map[pieceIndex]int),
			timerGen:    1,
		},
	}
	tor.superSeedLeaseTimerFired(1)
	if tor.superSeedingState.assignments[3] != nil {
		t.Fatal("expired assignment was not released")
	}
	if !tor.superSeedingState.available.Contains(3) {
		t.Fatal("expired assignment was not returned to the available set")
	}
	if !time.Now().Before(conn.superSeedLeaseBlockedUntil) {
		t.Fatal("slow peer was not temporarily deprioritized")
	}
}

func TestReplicaSeedCount(t *testing.T) {
	first := &PeerConn{wireState: new(peerWire.State)}
	second := &PeerConn{wireState: new(peerWire.State)}
	tor := &Torrent{
		_numPieces: 2,
		conns:      map[*PeerConn]struct{}{first: {}, second: {}},
	}
	first.t = tor
	second.t = tor
	first.wireState.RecvHaveAll()
	if got := tor.replicaSeedCountLocked(); got != 1 {
		t.Fatalf("unexpected replica seed count: %d", got)
	}
	second.wireState.RecvHaveAll()
	if got := tor.replicaSeedCountLocked(); got != 2 {
		t.Fatalf("unexpected replica seed count: %d", got)
	}
}

func TestSuperSeedingUploadIntegration(t *testing.T) {
	config := DefaultSuperSeedingConfig()
	config.ExitReplicaPeers = 1
	result := runSwarmScenario(t, swarmScenario{
		Name:                   "super-seeding",
		Profile:                swarmProfileSynthetic,
		Seeds:                  1,
		Leechers:               1,
		PieceLength:            32 << 10,
		Pieces:                 8,
		DropCompletedPeerConns: false,
		SuperSeeding:           true,
		SuperSeedingConfig:     config,
		Timeout:                20 * time.Second,
	})
	if !result.SuperSeedingEnabled || len(result.CompletionSeconds) != 1 {
		t.Fatalf("super seeded transfer incomplete: %+v", result)
	}
}

func TestSuperSeedingFiftyPeersWithConnectionLimit(t *testing.T) {
	choker := DefaultSeedChokerConfig()
	choker.Enabled = true
	choker.UploadSlots = 16
	choker.OptimisticSlots = 2
	choker.RoundInterval = time.Second
	choker.MinimumServiceTime = time.Second
	choker.PieceQuota = 4
	config := DefaultSuperSeedingConfig()
	config.ExitReplicaPeers = 3
	config.LeaseTimeout = 5 * time.Second
	result := runSwarmScenario(t, swarmScenario{
		Name:               "super-seeding-50-connection-limit",
		Profile:            swarmProfileSynthetic,
		Seeds:              1,
		Leechers:           50,
		PieceLength:        256 << 10,
		Pieces:             16,
		LeecherPeerFanout:  3,
		EstablishedConns:   30,
		HalfOpenConns:      8,
		TotalHalfOpenConns: 8,
		UploadChoker:       choker,
		SuperSeeding:       true,
		SuperSeedingConfig: config,
		Timeout:            30 * time.Second,
	})
	if !result.SuperSeedingEnabled || len(result.CompletionSeconds) != 50 {
		t.Fatalf("super seeded production topology incomplete: %+v", result)
	}
}

func TestSuperSeeding128MiBProductionRegression(t *testing.T) {
	if os.Getenv("TORRENT_SWARM_SUPER_SEEDING_128M") != "1" {
		t.Skip("set TORRENT_SWARM_SUPER_SEEDING_128M=1 to run the large production regression")
	}
	choker := DefaultSeedChokerConfig()
	choker.Enabled = true
	choker.UploadSlots = 16
	choker.OptimisticSlots = 2
	choker.RoundInterval = time.Second
	choker.MinimumServiceTime = time.Second
	choker.PieceQuota = 4
	config := DefaultSuperSeedingConfig()
	config.ExitReplicaPeers = 3
	config.LeaseTimeout = 10 * time.Second
	result := runSwarmScenario(t, swarmScenario{
		Name:               "super-seeding-128m-50",
		Profile:            swarmProfileBreezeProduction,
		Seeds:              1,
		Leechers:           50,
		PieceLength:        256 << 10,
		Pieces:             512,
		LeecherPeerFanout:  3,
		EstablishedConns:   30,
		HalfOpenConns:      8,
		TotalHalfOpenConns: 8,
		UploadChoker:       choker,
		SuperSeeding:       true,
		SuperSeedingConfig: config,
		Timeout:            2 * time.Minute,
	})
	if !result.SuperSeedingEnabled || len(result.CompletionSeconds) != 50 {
		t.Fatalf("128 MiB production regression incomplete: %+v", result)
	}
}
