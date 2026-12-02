package torrent

import (
	"testing"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/generics/heap"
	requestStrategy "github.com/anacrolix/torrent/internal/request-strategy"
	"github.com/anacrolix/torrent/metainfo"
)

func newStartupPickerTest(t *testing.T, threshold int) (*Client, *Torrent, *PeerConn) {
	t.Helper()
	cl := newTestingClient(t)
	cl.config.InitialPickerThreshold = threshold
	tor, _ := cl.AddTorrentOpt(AddTorrentOpts{InfoHash: testingTorrentInfoHash, Storage: &storageClient{}})
	if err := tor.setInfoUnlocked(&metainfo.Info{
		Pieces: make([]byte, 8*metainfo.HashSize), PieceLength: 32 << 10, Length: 256 << 10,
	}); err != nil {
		t.Fatal(err)
	}
	peer := newTestingPeerConns(cl, tor, 1)[0]
	peer.initMessageWriter()
	cl.lock()
	t.Cleanup(cl.unlock)
	peer.onPeerSentHaveAll()
	peer.wireState.RecvUnchoke()
	for i := range tor.numPieces() {
		tor.pieceRequestOrder[i] = i
		tor.pieces[i].priority.Raise(PiecePriorityNormal)
		tor.updatePiecePriorityNoRequests(i)
	}
	return cl, tor, peer
}

func TestStartupPickerTransition(t *testing.T) {
	_, tor, peer := newStartupPickerTest(t, 4)
	// Random preference favors piece 0, while rarity favors piece 1.
	tor.pieces[0].relativeAvailability += 3
	defer func() { tor.pieces[0].relativeAvailability -= 3 }()
	tor.updatePieceRequestOrderPiece(0)
	first := func(want int) {
		t.Helper()
		var candidate int = -1
		tor.getRequestablePieces(func(_ metainfo.Hash, i int, _ requestStrategy.PieceRequestOrderState) bool {
			candidate = i
			return false
		})
		next := peer.getDesiredRequestState()
		queue := heap.InterfaceForSlice(&next.Requests.requestIndexes, next.Requests.lessByValue)
		heap.Init(queue)
		got := tor.pieceIndexOfRequestIndex(heap.Pop(queue))
		if candidate != want || got != want {
			t.Fatalf("candidate=%d heap=%d want=%d", candidate, got, want)
		}
	}
	first(0)
	// A received partial outranks the random preference, without a global partial flag.
	tor.piece(1).unpendChunkIndex(0)
	first(1)
	tor.piece(1).pendChunkIndex(0)
	// Simulate loading/resuming verified pieces through the production completion path.
	for i := 4; i < 8; i++ {
		tor.setPieceCompletion(i, g.Some(true))
	}
	first(1)
	if tor.requestStrategyPieceOrderState(0).Availability != 4 {
		t.Fatal("startup destroyed actual availability")
	}
	tor.setPieceCompletion(7, g.Some(false))
	first(0)
}

func TestStartupPickerRequestLifecycle(t *testing.T) {
	cl, tor, peer := newStartupPickerTest(t, 4)
	cl.config.Endgame = DefaultEndgameConfig()
	cl.config.Endgame.Enabled = true
	cl.config.Endgame.DuplicateGrace = 0
	other := newTestingPeerConns(cl, tor, 1)[0]
	other.initMessageWriter()
	other.onPeerSentHaveAll()
	other.wireState.RecvUnchoke()
	r := tor.pieceRequestIndexBegin(1)
	check := func(count int, partial bool) {
		t.Helper()
		state := tor.getPieceRequestOrder().Get(tor.pieceRequestOrderKey(1)).Value
		if tor.startupPieceRequests[1] != count || state.Partial != partial {
			t.Fatalf("count=%d partial=%v, want %d/%v", tor.startupPieceRequests[1], state.Partial, count, partial)
		}
	}
	peer.mustRequest(r)
	check(1, true)
	peer.mustRequest(r)  // A repeated request is not another unique block.
	other.mustRequest(r) // Nor is a duplicate endgame holder.
	check(1, true)
	peer.cancel(r) // Promote the duplicate; the partial must stay live.
	check(1, true)
	other.cancel(r)
	check(0, false)
	// Received data keeps the piece partial even after its last request is removed.
	peer.mustRequest(r + 1)
	tor.piece(1).unpendChunkIndex(0)
	peer.cancel(r + 1)
	check(0, true)
	tor.piece(1).pendChunkIndex(0)
	peer.mustRequest(r + 1)
	peer.close()
	check(0, false)
	// An unavailable partial must not block fresh work for this peer.
	tor.piece(1).unpendChunkIndex(0)
	other.wireState.RecvHaveNone()
	other.wireState.RecvHave(0, g.Some(tor.numPieces()))
	next := other.getDesiredRequestState()
	if len(next.Requests.requestIndexes) != 2 {
		t.Fatalf("fresh fallback=%v", next.Requests.requestIndexes)
	}
}

func TestStartupPickerDisabled(t *testing.T) {
	for _, threshold := range []int{0, -1} {
		_, tor, _ := newStartupPickerTest(t, threshold)
		if tor.startupPickerActive() || tor.requestStrategyPieceOrderState(0).IgnoreRarity {
			t.Fatal("non-positive threshold enabled startup")
		}
	}
}
