package torrent

import (
	"testing"
	"time"
	"weak"

	peerWire "github.com/anacrolix/torrent/internal/peer-wire"
	"github.com/anacrolix/torrent/metainfo"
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
