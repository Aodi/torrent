package torrent

import (
	"testing"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/generics/heap"
	requestStrategy "github.com/anacrolix/torrent/internal/request-strategy"
	"github.com/anacrolix/torrent/metainfo"
)

func newStartupPickerTest(t *testing.T, threshold int, ratio float64) (*Client, *Torrent, *PeerConn) {
	t.Helper()
	cl := newTestingClient(t)
	cl.config.InitialPickerThreshold = threshold
	cl.config.InitialPickerThresholdRatio = ratio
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
	t.Run("absolute", func(t *testing.T) { testStartupPickerTransition(t, 4, 0) })
	t.Run("ratioOnly", func(t *testing.T) { testStartupPickerTransition(t, 0, 0.5) })
}

func testStartupPickerTransition(t *testing.T, threshold int, ratio float64) {
	_, tor, peer := newStartupPickerTest(t, threshold, ratio)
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
	for i := 4; i < 7; i++ {
		tor.setPieceCompletion(i, g.Some(true))
	}
	first(0)
	tor.setPieceCompletion(7, g.Some(true))
	first(1)
	if tor.requestStrategyPieceOrderState(0).Availability != 4 {
		t.Fatal("startup destroyed actual availability")
	}
	tor.setPieceCompletion(7, g.Some(false))
	first(0)
}

func TestStartupPickerRatioThreshold(t *testing.T) {
	// ceil(8 * 0.4) = 4, unless the absolute threshold is higher.
	for _, tc := range []struct{ threshold, want int }{{1, 4}, {6, 6}} {
		_, tor, _ := newStartupPickerTest(t, tc.threshold, 0.4)
		if got := tor.initialPickerThreshold(); got != tc.want {
			t.Fatalf("absolute=%d ratio=0.4: threshold=%d, want %d", tc.threshold, got, tc.want)
		}
	}
}

func TestInitialPickerThreshold(t *testing.T) {
	for _, tc := range []struct {
		pieces, absolute int
		ratio            float64
		limit, want      int
	}{
		{100, 0, 0.07, 0, 7},
		{100, 0, 0.070001, 0, 8},
		{100, 0, 1, 0, 100},
		{0, 0, 0.1, 64, 0},
		{102400, 4, 0.01, 64, 64},
		{100, 8, 0, 4, 4},
		{100, 0, 0, 4, 0},
	} {
		cfg := &ClientConfig{InitialPickerThreshold: tc.absolute, InitialPickerThresholdRatio: tc.ratio, InitialPickerThresholdMax: tc.limit}
		var tor Torrent
		tor.cl = &Client{config: cfg}
		tor._numPieces = tc.pieces
		if got := tor.initialPickerThreshold(); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}

func BenchmarkInitialPickerThreshold(b *testing.B) {
	for _, tc := range []struct {
		name  string
		ratio float64
		limit int
	}{
		{"absolute", 0, 0},
		{"ratio", 0.01, 0},
		{"capped", 0.01, 64},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := &ClientConfig{InitialPickerThreshold: 4, InitialPickerThresholdRatio: tc.ratio, InitialPickerThresholdMax: tc.limit}
			var tor Torrent
			tor.cl = &Client{config: cfg}
			tor._numPieces = 102400
			b.ReportAllocs()
			for b.Loop() {
				tor.initialPickerThreshold()
			}
		})
	}
}

func TestStartupPickerRequestLifecycle(t *testing.T) {
	cl, tor, peer := newStartupPickerTest(t, 4, 0)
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
		_, tor, _ := newStartupPickerTest(t, threshold, 0)
		if tor.startupPickerActive() || tor.requestStrategyPieceOrderState(0).IgnoreRarity {
			t.Fatal("non-positive threshold enabled startup")
		}
	}
}
