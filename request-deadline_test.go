package torrent

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	peerWire "github.com/anacrolix/torrent/internal/peer-wire"
	"github.com/anacrolix/torrent/metainfo"
	pp "github.com/anacrolix/torrent/peer_protocol"
)

func TestExpiredRequestIndexesOnlyReturnsStaleRequests(t *testing.T) {
	now := time.Unix(1000, 0)
	timeout := 5 * time.Second
	peer := &PeerConn{wireState: new(peerWire.State)}
	oldRequest := RequestIndex(1)
	newRequest := RequestIndex(2)
	peer.requestIndexes().Requests.Add(oldRequest)
	peer.requestIndexes().Requests.Add(newRequest)
	tor := &Torrent{requestState: map[RequestIndex]requestState{
		oldRequest: {
			peer: weak.Make(peer),
			when: now.Add(-timeout),
			holders: map[*PeerConn]time.Time{
				peer: now.Add(-timeout),
			},
		},
		newRequest: {
			peer: weak.Make(peer),
			when: now.Add(-timeout + time.Millisecond),
			holders: map[*PeerConn]time.Time{
				peer: now.Add(-timeout + time.Millisecond),
			},
		},
	}}

	got := tor.expiredRequestIndexes(peer, now, timeout)
	if len(got) != 1 || got[0] != oldRequest {
		t.Fatalf("expired requests = %v, want [%v]", got, oldRequest)
	}
	earliest, ok := tor.nextRequestExpiry(peer)
	if !ok || !earliest.Equal(now.Add(-timeout)) {
		t.Fatalf("next expiry = %v, %v; want %v, true", earliest, ok, now.Add(-timeout))
	}
}

func TestExpiredRequestIndexesUsesLegacySingleHolderTime(t *testing.T) {
	now := time.Unix(1000, 0)
	timeout := 5 * time.Second
	peer := &PeerConn{wireState: new(peerWire.State)}
	req := RequestIndex(3)
	peer.requestIndexes().Requests.Add(req)
	tor := &Torrent{requestState: map[RequestIndex]requestState{
		req: {
			peer: weak.Make(peer),
			when: now.Add(-timeout),
		},
	}}

	got := tor.expiredRequestIndexes(peer, now, timeout)
	if len(got) != 1 || got[0] != req {
		t.Fatalf("expired requests = %v, want [%v]", got, req)
	}
}

func TestRequestSnubLimitsWindowAndProgressClearsIt(t *testing.T) {
	pc := &PeerConn{
		cl: &Client{config: &ClientConfig{
			RequestPipeline: RequestPipelineConfig{
				Enabled:     true,
				MinRequests: 2,
				MaxRequests: 32,
			},
			RequestStallTimeout: time.Second,
		}},
		t:                     &Torrent{},
		wireState:             new(peerWire.State),
		PeerMaxRequests:       100,
		adaptiveRequestWindow: 20,
	}
	pc.setRequestSnubbedLocked(true)
	if got := pc.nominalMaxRequests(); got != 1 {
		t.Fatalf("snubbed request window = %d, want 1", got)
	}
	pc.noteRequestProgress()
	if pc.requestSnubbed {
		t.Fatal("useful progress did not clear request snub")
	}
	if got := pc.nominalMaxRequests(); got != 20 {
		t.Fatalf("restored request window = %d, want 20", got)
	}
}

func TestRequestStallTimerCancelsOnlyExpiredRequests(t *testing.T) {
	cl := newTestingClient(t)
	tor, new := cl.AddTorrentOpt(AddTorrentOpts{
		InfoHash: testingTorrentInfoHash,
		Storage:  &storageClient{},
	})
	if !new {
		t.Fatal("torrent was not new")
	}
	if err := tor.setInfoUnlocked(&metainfo.Info{
		Pieces:      make([]byte, 2*metainfo.HashSize),
		PieceLength: 32 << 10,
		Length:      64 << 10,
	}); err != nil {
		t.Fatal(err)
	}
	cl.config.RequestStallTimeout = time.Second
	peer := newTestingPeerConns(cl, tor, 1)[0]
	peer.initMessageWriter()
	peer.initRequestStallTimer()
	oldReq := tor.requestIndexFromRequest(Request{Index: 0})
	newReq := tor.requestIndexFromRequest(Request{Index: 1})
	now := time.Now()
	cl.lock()
	peer.wireState.RecvUnchoke()
	for _, req := range []RequestIndex{oldReq, newReq} {
		peer.wireState.SentRequest(tor.requestIndexToRequest(req))
		peer.requestIndexes().Requests.Add(req)
	}
	tor.requestState[oldReq] = requestState{
		peer:    weak.Make(peer),
		when:    now.Add(-2 * time.Second),
		holders: map[*PeerConn]time.Time{peer: now.Add(-2 * time.Second)},
	}
	tor.requestState[newReq] = requestState{
		peer:    weak.Make(peer),
		when:    now,
		holders: map[*PeerConn]time.Time{peer: now},
	}
	cl.unlock()

	peer.requestStallTimerFunc()

	cl.lock()
	defer cl.unlock()
	if peer.requestIndexes().Requests.Contains(oldReq) {
		t.Fatal("expired request was retained")
	}
	if !peer.requestIndexes().Requests.Contains(newReq) {
		t.Fatal("fresh request was cancelled")
	}
	if !peer.requestSnubbed {
		t.Fatal("peer was not snubbed after request expiry")
	}
}

func TestRequestDeadlineRecoversWithheldBlockOverTCP(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testWithheldBlockRecovery(t, false) })
	t.Run("pipeline", func(t *testing.T) { testWithheldBlockRecovery(t, true) })
}

func testWithheldBlockRecovery(t *testing.T, pipeline bool) {
	t.Helper()
	s := swarmScenarioForProfile(t, swarmProfileSynthetic)
	s.Pieces = 4
	s.RequestStallTimeout = 500 * time.Millisecond
	s.RequestPipeline.Enabled = pipeline
	f := newSwarmFixture(t, s)
	var withheld atomic.Bool
	bad := newSwarmClient(t, f.seedDataDir, true, s, 3, func(cfg *ClientConfig) {
		cfg.Callbacks.ReadMessage = func(peer *PeerConn, msg *pp.Message) {
			if !peer.wireState.Choking() && peer._stats.BytesWrittenData.Int64() > 0 && msg.Type == pp.Request && withheld.CompareAndSwap(false, true) {
				// Fault injection: discard one request, while serving every other request normally.
				msg.Type = pp.Interested
			}
		}
	})
	defer bad.Close()
	addSwarmTorrent(t, bad, f, true)
	leecher := newSwarmClient(t, t.TempDir(), false, s, 3)
	defer leecher.Close()
	tor := addSwarmTorrent(t, leecher, f, false)
	tor.AddClientPeer(bad)
	deadline := time.Now().Add(5 * time.Second)
	timeouts := 0
	for timeouts == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		leecher.rLock()
		timeouts = tor.requestStallTimeouts
		leecher.rUnlock()
	}
	stats := tor.Stats()
	if !withheld.Load() || timeouts == 0 || stats.BytesReadUsefulData.Int64() < 2*int64(defaultChunkSize) {
		t.Fatalf("fault path did not trigger: withheld=%v timeouts=%d useful=%d %s", withheld.Load(), timeouts, stats.BytesReadUsefulData.Int64(), swarmTorrentDiagnostic(tor))
	}
	if pipeline && stats.BytesReadUsefulData.Int64() < f.payloadSize-int64(defaultChunkSize) {
		t.Fatalf("slow block prevented pipeline refill: useful=%d/%d", stats.BytesReadUsefulData.Int64(), f.payloadSize)
	}
	healthyDir := t.TempDir()
	if err := writeSwarmPayload(filepath.Join(healthyDir, "payload.bin"), f.payloadSize); err != nil {
		t.Fatal(err)
	}
	healthy := newSwarmClient(t, healthyDir, true, s, 3)
	defer healthy.Close()
	addSwarmTorrent(t, healthy, f, true)
	tor.AddClientPeer(healthy)
	select {
	case <-tor.Complete().On():
	case <-time.After(5 * time.Second):
		t.Fatalf("healthy peer did not recover withheld data: %s", swarmTorrentDiagnostic(tor))
	}
}
