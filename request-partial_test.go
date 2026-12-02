package torrent

import (
	"testing"
	"time"
	"weak"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/generics/heap"
	requestStrategy "github.com/anacrolix/torrent/internal/request-strategy"
	"github.com/anacrolix/torrent/metainfo"
)

func TestPartialPieceRequestHeap(t *testing.T) {
	for _, startup := range []bool{false, true} {
		mode := "partial/"
		if startup {
			mode = "startup/"
		}
		for _, tc := range []struct {
			name             string
			enabled          bool
			fresh, partial   PiecePriority
			freshHeldBy      string
			partialAvailable int
			wantPartial      bool
		}{
			{"disabled preserves rarity", false, PiecePriorityNormal, PiecePriorityNormal, "", 4, false},
			{"partial beats preference", true, PiecePriorityNormal, PiecePriorityNormal, "", 1, true},
			{"partial beats rarity", true, PiecePriorityNormal, PiecePriorityNormal, "", 4, true},
			{"urgent fresh wins", true, PiecePriorityNow, PiecePriorityNormal, "", 1, false},
			{"urgent partial wins", true, PiecePriorityNormal, PiecePriorityNow, "", 4, true},
			{"readahead stays sequential", true, PiecePriorityReadahead, PiecePriorityReadahead, "", 1, false},
			{"retain own requests", true, PiecePriorityNormal, PiecePriorityNormal, "self", 1, false},
			{"free partial before stealing", true, PiecePriorityNormal, PiecePriorityNormal, "other", 1, true},
		} {
			t.Run(mode+tc.name, func(t *testing.T) {
				cl := newTestingClient(t)
				cl.config.PreferPartialPieces = tc.enabled && !startup
				if tc.enabled && startup {
					cl.config.InitialPickerThreshold = 4
				}
				tor := cl.newTorrentForTesting()
				if err := tor.setInfoUnlocked(&metainfo.Info{
					Pieces: make([]byte, 2*metainfo.HashSize), PieceLength: 32 << 10, Length: 64 << 10,
				}); err != nil {
					t.Fatal(err)
				}
				peers := newTestingPeerConns(cl, tor, 2)
				cl.lock()
				defer cl.unlock()
				peer := peers[0]
				peer.wireState.RecvUnchoke()
				tor.pieceRequestOrder[0], tor.pieceRequestOrder[1] = 0, 1
				states := &tor.requestPieceStates
				states.Set(0, requestStrategy.PieceRequestOrderState{Priority: tc.fresh, Availability: 1,
					IgnoreRarity: tc.enabled && startup && tc.fresh != PiecePriorityReadahead})
				states.Set(1, requestStrategy.PieceRequestOrderState{Priority: tc.partial, Partial: true, Availability: tc.partialAvailable,
					IgnoreRarity: tc.enabled && startup && tc.partial != PiecePriorityReadahead})
				if tc.freshHeldBy != "" {
					holder := peer
					if tc.freshHeldBy == "other" {
						holder = peers[1]
					}
					tor.requestState[0] = requestState{peer: weak.Make(holder), when: time.Now()}
					defer delete(tor.requestState, 0)
				}
				requests := desiredPeerRequests{peer: peer, pieceStates: states, pieceStatesGen: states.gen,
					requestIndexes: []RequestIndex{0, tor.pieceRequestIndexBegin(1)}}
				queue := heap.InterfaceForSlice(&requests.requestIndexes, requests.lessByValue)
				heap.Init(queue)
				if got := tor.pieceIndexOfRequestIndex(heap.Pop(queue)); (got == 1) != tc.wantPartial {
					t.Fatalf("first piece=%d, wantPartial=%v", got, tc.wantPartial)
				}
			})
		}
	}
}

func TestPartialPieceCandidateHeapAndFallback(t *testing.T) {
	cl := newTestingClient(t)
	cl.config.PreferPartialPieces = true
	tor, _ := cl.AddTorrentOpt(AddTorrentOpts{InfoHash: testingTorrentInfoHash, Storage: &storageClient{}})
	if err := tor.setInfoUnlocked(&metainfo.Info{
		Pieces: make([]byte, 2*metainfo.HashSize), PieceLength: 32 << 10, Length: 64 << 10,
	}); err != nil {
		t.Fatal(err)
	}
	peer := cl.newConnection(nil, newConnectionOpts{network: "test"})
	peer.setTorrent(tor)
	cl.lock()
	defer cl.unlock()
	peer.onPeerSentHaveAll()
	peer.wireState.RecvUnchoke()
	for i := range 2 {
		tor.pieceRequestOrder[i] = i
		tor.pieces[i].priority.Raise(PiecePriorityNormal)
		tor.updatePiecePriorityNoRequests(i)
	}
	tor.piece(1).unpendChunkIndex(0)
	next := peer.getDesiredRequestState()
	queue := heap.InterfaceForSlice(&next.Requests.requestIndexes, next.Requests.lessByValue)
	heap.Init(queue)
	if got := heap.Pop(queue); got != tor.pieceRequestIndexBegin(1)+1 {
		t.Fatalf("candidate-to-heap lost partial preference: request=%d", got)
	}
	// If this peer cannot serve the partial, fresh work must remain requestable.
	peer.wireState.RecvHaveNone()
	peer.wireState.RecvHave(0, g.Some(tor.numPieces()))
	next = peer.getDesiredRequestState()
	if len(next.Requests.requestIndexes) != 2 {
		t.Fatalf("partial unavailable: want two fresh blocks, got %v", next.Requests.requestIndexes)
	}
	for _, req := range next.Requests.requestIndexes {
		if tor.pieceIndexOfRequestIndex(req) != 0 {
			t.Fatal("requested partial not held by peer")
		}
	}
}
