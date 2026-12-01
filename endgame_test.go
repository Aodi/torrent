package torrent

import (
	"testing"
	"time"
	"weak"
)

func TestEndgameConfigDuplicateEligibility(t *testing.T) {
	config := DefaultEndgameConfig()
	if config.canDuplicate(1<<20, 1, time.Second) {
		t.Fatal("disabled endgame allowed a duplicate")
	}
	config.Enabled = true
	for _, tc := range []struct {
		name      string
		remaining int64
		holders   int
		age       time.Duration
		want      bool
	}{
		{"outside threshold", config.ThresholdBytes + 1, 1, time.Second, false},
		{"fanout reached", 1, 2, time.Second, false},
		{"too soon", 1, 1, config.DuplicateGrace - 1, false},
		{"eligible", 1, 1, config.DuplicateGrace, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := config.canDuplicate(tc.remaining, tc.holders, tc.age); got != tc.want {
				t.Fatalf("canDuplicate() = %v", got)
			}
		})
	}
}

func TestEndgameHolderPromotion(t *testing.T) {
	now := time.Unix(1000, 0)
	a, b, c := new(PeerConn), new(PeerConn), new(PeerConn)
	req := RequestIndex(1)
	tor := &Torrent{requestState: map[RequestIndex]requestState{
		req: {
			peer: weak.Make(a),
			when: now,
			holders: map[*PeerConn]time.Time{
				a: now,
				b: now.Add(time.Second),
			},
		},
	}}
	tor.removeRequestHolder(req, a)
	state, ok := tor.requestState[req]
	if !ok || state.peer.Value() != b || state.holderCount() != 1 {
		t.Fatalf("promotion failed: %+v", state)
	}
	if !tor.requestHeldByAnotherPeer(req, c) {
		t.Fatal("promoted duplicate should block another request")
	}
	if tor.requestHeldByAnotherPeer(req, b) {
		t.Fatal("current holder should not block its own request")
	}
	tor.removeRequestHolder(req, b)
	if _, ok := tor.requestState[req]; ok {
		t.Fatal("request state remained after last holder left")
	}
}

func TestEndgameDuplicateRemovalKeepsPrimary(t *testing.T) {
	now := time.Unix(1000, 0)
	a, b := new(PeerConn), new(PeerConn)
	req := RequestIndex(1)
	tor := &Torrent{requestState: map[RequestIndex]requestState{
		req: {
			peer: weak.Make(a),
			when: now,
			holders: map[*PeerConn]time.Time{
				a: now,
				b: now,
			},
		},
	}}
	tor.removeRequestHolder(req, b)
	state := tor.requestState[req]
	if state.peer.Value() != a || state.holderCount() != 1 {
		t.Fatalf("primary changed after duplicate removal: %+v", state)
	}
}

func TestEndgameUploadIntegration(t *testing.T) {
	config := DefaultEndgameConfig()
	config.Enabled = true
	config.DuplicateGrace = 0
	scenario := swarmScenario{
		Name:                   "endgame",
		Profile:                swarmProfileSynthetic,
		Seeds:                  1,
		Leechers:               2,
		PieceLength:            32 << 10,
		Pieces:                 8,
		LeecherPeerFanout:      1,
		DropCompletedPeerConns: false,
		Endgame:                config,
		Timeout:                20 * time.Second,
	}
	fixture := newSwarmFixture(t, scenario)
	seedClient := newSwarmClient(t, fixture.seedDataDir, true, scenario, 3)
	defer seedClient.Close()
	addSwarmTorrent(t, seedClient, fixture, true)
	leecherClients := make([]*Client, 0, 2)
	leechers := make([]*Torrent, 0, 2)
	for range 2 {
		client := newSwarmClient(t, t.TempDir(), false, scenario, 3)
		leecherClients = append(leecherClients, client)
		leechers = append(leechers, addSwarmTorrent(t, client, fixture, false))
		defer client.Close()
	}
	for _, leecher := range leechers {
		leecher.AddClientPeer(seedClient)
	}
	deadline := time.Now().Add(scenario.Timeout)
	for {
		complete := 0
		for _, leecher := range leechers {
			if leecher.Complete().Bool() {
				complete++
			}
		}
		if complete == len(leechers) {
			break
		}
		if time.Now().After(deadline) {
			for i, leecher := range leechers {
				leecher.cl.rLock()
				t.Logf(
					"leecher %d: bytes=%d requests=%d duplicates=%d",
					i,
					leecher.BytesCompleted(),
					len(leecher.requestState),
					leecher.endgameDuplicateRequests,
				)
				leecher.cl.rUnlock()
			}
			t.Fatal("endgame transfer stalled")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
