package torrent

import (
	"reflect"
	"testing"
	"time"
)

func seedChokerTestPeer(id byte) seedChokerPeer {
	var peerID PeerID
	peerID[len(peerID)-1] = id
	return seedChokerPeer{
		ID:         peerID,
		Interested: true,
	}
}

func seedChokerDecisionIDs(decisions []seedChokerDecision) (ret []byte) {
	for _, decision := range decisions {
		ret = append(ret, decision.ID[len(decision.ID)-1])
	}
	return
}

func TestSeedChokerSelectsSlotsAndFiltersPeers(t *testing.T) {
	config := DefaultSeedChokerConfig()
	planner := seedChokerPlanner{config: config}
	peers := []seedChokerPeer{
		seedChokerTestPeer(1),
		seedChokerTestPeer(2),
		seedChokerTestPeer(3),
		seedChokerTestPeer(4),
	}
	peers[1].Interested = false
	peers[2].Seed = true
	if decisions := planner.plan(peers, time.Now(), 1024, 10240); decisions != nil {
		t.Fatalf("disabled choker returned %v", decisions)
	}

	config.Enabled = true
	config.UploadSlots = 2
	config.OptimisticSlots = 0
	planner.config = config
	decisions := planner.plan(peers, time.Now(), 1024, 10240)
	if got := seedChokerDecisionIDs(decisions); !reflect.DeepEqual(got, []byte{1, 4}) {
		t.Fatalf("selected peers = %v", got)
	}
}

func TestSeedChokerRoundRobinQuota(t *testing.T) {
	now := time.Unix(1000, 0)
	old := seedChokerTestPeer(1)
	old.Unchoked = true
	old.UploadedSinceUnchoke = 30
	old.UploadedInLastRound = 100
	old.LastUnchokedAt = now.Add(-2 * time.Minute)
	newPeer := seedChokerTestPeer(2)
	planner := seedChokerPlanner{config: SeedChokerConfig{
		Enabled:            true,
		UploadSlots:        1,
		MinimumServiceTime: time.Minute,
		PieceQuota:         2,
	}}
	decisions := planner.plan([]seedChokerPeer{old, newPeer}, now, 10, 1000)
	if got := seedChokerDecisionIDs(decisions); !reflect.DeepEqual(got, []byte{2}) {
		t.Fatalf("selected peers = %v", got)
	}
}

func TestSeedChokerModes(t *testing.T) {
	now := time.Unix(1000, 0)
	peers := []seedChokerPeer{
		seedChokerTestPeer(1),
		seedChokerTestPeer(2),
		seedChokerTestPeer(3),
	}
	peers[0].PiecesHeld = 0
	peers[1].PiecesHeld = 5
	peers[2].PiecesHeld = 10
	peers[1].UploadedInLastRound = 100
	planner := seedChokerPlanner{config: SeedChokerConfig{
		Enabled:         true,
		UploadSlots:     2,
		OptimisticSlots: 0,
		Mode:            SeedChokerAntiLeech,
	}}
	decisions := planner.plan(peers, now, 100, 1000)
	if got := seedChokerDecisionIDs(decisions); !reflect.DeepEqual(got, []byte{1, 3}) {
		t.Fatalf("anti-leech selected peers = %v", got)
	}

	planner.config.Mode = SeedChokerFastestUpload
	planner.config.UploadSlots = 1
	peers[1].UploadedInLastRound = 200
	decisions = planner.plan(peers, now, 100, 1000)
	if got := seedChokerDecisionIDs(decisions); !reflect.DeepEqual(got, []byte{2}) {
		t.Fatalf("fastest-upload selected peers = %v", got)
	}
}

func TestSeedChokerOptimisticRotation(t *testing.T) {
	now := time.Unix(1000, 0)
	peers := []seedChokerPeer{
		seedChokerTestPeer(1),
		seedChokerTestPeer(2),
		seedChokerTestPeer(3),
		seedChokerTestPeer(4),
	}
	peers[0].UploadedInLastRound = 100
	peers[1].LastOptimisticAt = now.Add(-3 * time.Minute)
	peers[2].LastOptimisticAt = now.Add(-2 * time.Minute)
	peers[3].LastOptimisticAt = now.Add(-time.Minute)
	planner := seedChokerPlanner{config: SeedChokerConfig{
		Enabled:         true,
		UploadSlots:     2,
		OptimisticSlots: 1,
	}}
	decisions := planner.plan(peers, now, 100, 1000)
	if len(decisions) != 2 || !decisions[1].Optimistic || decisions[1].ID != peers[1].ID {
		t.Fatalf("first decisions = %+v", decisions)
	}

	peers[1].LastOptimisticAt = now
	decisions = planner.plan(peers, now, 100, 1000)
	if len(decisions) != 2 || !decisions[1].Optimistic || decisions[1].ID != peers[2].ID {
		t.Fatalf("rotated decisions = %+v", decisions)
	}
}

func TestSeedChokerOptimisticSlotsRespectUploadBudget(t *testing.T) {
	config := SeedChokerConfig{
		Enabled:         true,
		UploadSlots:     1,
		OptimisticSlots: 2,
	}
	peers := []seedChokerPeer{
		seedChokerTestPeer(1),
		seedChokerTestPeer(2),
		seedChokerTestPeer(3),
	}
	decisions := (seedChokerPlanner{config: config}).plan(peers, time.Unix(1000, 0), 100, 1000)
	if len(decisions) != config.UploadSlots {
		t.Fatalf("selected %d peers with upload budget %d", len(decisions), config.UploadSlots)
	}
	if !decisions[0].Optimistic {
		t.Fatalf("expected the sole slot to be optimistic: %+v", decisions[0])
	}
	if got := config.normalized().OptimisticSlots; got != config.UploadSlots {
		t.Fatalf("normalized optimistic slots = %d, want %d", got, config.UploadSlots)
	}
}

func TestSeedChokerReciprocalPrefersActiveDownloaders(t *testing.T) {
	low := seedChokerTestPeer(1)
	low.DownloadedInLastRound = 32 << 10
	high := seedChokerTestPeer(2)
	high.DownloadedInLastRound = 256 << 10
	decisions := (seedChokerPlanner{config: SeedChokerConfig{
		Enabled:         true,
		Mode:            SeedChokerReciprocal,
		UploadSlots:     1,
		OptimisticSlots: 0,
	}}).plan([]seedChokerPeer{low, high}, time.Unix(1000, 0), 100, 1000)
	if got := seedChokerDecisionIDs(decisions); !reflect.DeepEqual(got, []byte{2}) {
		t.Fatalf("reciprocal selected peers = %v", got)
	}
}

func TestSeedChokerReciprocalKeepsNewcomerOptimisticSlot(t *testing.T) {
	now := time.Unix(1000, 0)
	contributor := seedChokerTestPeer(1)
	contributor.DownloadedInLastRound = 256 << 10
	contributor.LastOptimisticAt = now
	incumbent := seedChokerTestPeer(2)
	incumbent.LastOptimisticAt = now
	newcomer := seedChokerTestPeer(3)
	decisions := (seedChokerPlanner{config: SeedChokerConfig{
		Enabled: true, Mode: SeedChokerReciprocal, UploadSlots: 2, OptimisticSlots: 1,
	}}).plan([]seedChokerPeer{incumbent, newcomer, contributor}, now, 100, 1000)
	if len(decisions) != 2 || decisions[0].ID != contributor.ID ||
		decisions[1].ID != newcomer.ID || !decisions[1].Optimistic {
		t.Fatalf("newcomer lost optimistic eligibility: %+v", decisions)
	}
}

func TestSeedChokerRoleSpecific(t *testing.T) {
	s := swarmScenarioForProfile(t, swarmProfileSynthetic)
	s.UploadChoker.Enabled = true
	s.UploadChoker.Mode = SeedChokerRoleAware
	f := newSwarmFixture(t, s)
	for _, seed := range []bool{false, true} {
		dir := t.TempDir()
		if seed {
			dir = f.seedDataDir
		}
		cl := newSwarmClient(t, dir, seed, s, 2)
		tor := addSwarmTorrent(t, cl, f, seed)
		cl.lock()
		got := tor.effectiveUploadChokerConfig()
		cl.unlock()
		cl.Close()
		want := SeedChokerReciprocal
		if seed {
			want = SeedChokerRoundRobin
		}
		if !got.Enabled || got.Mode != want {
			t.Fatalf("seed=%v got=%+v want=%v", seed, got, want)
		}
	}
}

func TestSeedChokerDeterministicTieBreak(t *testing.T) {
	now := time.Unix(1000, 0)
	planner := seedChokerPlanner{config: SeedChokerConfig{
		Enabled:     true,
		UploadSlots: 2,
	}}
	peers := []seedChokerPeer{
		seedChokerTestPeer(2),
		seedChokerTestPeer(1),
	}
	first := planner.plan(peers, now, 100, 1000)
	second := planner.plan([]seedChokerPeer{peers[1], peers[0]}, now, 100, 1000)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("non-deterministic plans: %v != %v", first, second)
	}
}

func TestSeedChokerFeatureOffAllowsUpload(t *testing.T) {
	tor := &Torrent{cl: &Client{config: &ClientConfig{
		SeedChoker: DefaultSeedChokerConfig(),
	}}}
	if !tor.seedChokerAllowsUpload(&PeerConn{}) {
		t.Fatal("disabled seed choker restricted upload")
	}
}

func TestUploadChokerAppliesOutsideSeeding(t *testing.T) {
	config := DefaultSeedChokerConfig()
	config.Enabled = true
	config.UploadSlots = 3
	tor := &Torrent{cl: &Client{config: &ClientConfig{UploadChoker: config}}}
	got := tor.effectiveUploadChokerConfig()
	if !got.Enabled || got.UploadSlots != 3 {
		t.Fatalf("upload choker config = %+v", got)
	}
}

func TestSeedChokerStateRoundInterval(t *testing.T) {
	now := time.Unix(1000, 0)
	config := DefaultSeedChokerConfig()
	config.Enabled = true
	config.UploadSlots = 1
	config.OptimisticSlots = 0
	config.RoundInterval = 10 * time.Second
	peers := []seedChokerPeer{
		seedChokerTestPeer(1),
		seedChokerTestPeer(2),
	}
	var state seedChokerState
	if !state.update(peers, config, now, 100, 1000) {
		t.Fatal("first plan did not change selection")
	}
	if _, ok := state.selected[peers[0].ID]; !ok {
		t.Fatalf("missing first selection: %+v", state.selected)
	}
	if state.update(peers, config, now.Add(5*time.Second), 100, 1000) {
		t.Fatal("selection changed before the round interval")
	}
	peers[0].UploadedInLastRound = 0
	peers[1].UploadedInLastRound = 100
	if !state.update(peers, config, now.Add(10*time.Second), 100, 1000) {
		t.Fatal("selection did not change at the next round")
	}
	if _, ok := state.selected[peers[1].ID]; !ok {
		t.Fatalf("missing rotated selection: %+v", state.selected)
	}
}

func TestSeedChokerUploadIntegration(t *testing.T) {
	config := DefaultSeedChokerConfig()
	config.Enabled = true
	config.UploadSlots = 8
	config.OptimisticSlots = 1
	config.RoundInterval = 100 * time.Millisecond
	scenario := swarmScenario{
		Name:                   "seed-choker",
		Profile:                swarmProfileSynthetic,
		Seeds:                  1,
		Leechers:               2,
		PieceLength:            32 << 10,
		Pieces:                 4,
		DropCompletedPeerConns: false,
		SeedChoker:             config,
		Timeout:                10 * time.Second,
	}
	fixture := newSwarmFixture(t, scenario)
	seedClient := newSwarmClient(t, fixture.seedDataDir, true, scenario, 2)
	defer seedClient.Close()
	seedTorrent := addSwarmTorrent(t, seedClient, fixture, true)
	leecherClients := make([]*Client, 0, 2)
	leecherTorrents := make([]*Torrent, 0, 2)
	for range 2 {
		leecherClient := newSwarmClient(t, t.TempDir(), false, scenario, 3)
		leecherClients = append(leecherClients, leecherClient)
		leecherTorrents = append(leecherTorrents, addSwarmTorrent(t, leecherClient, fixture, false))
		defer leecherClient.Close()
	}
	start := time.Now()
	for _, leecherTorrent := range leecherTorrents {
		leecherTorrent.AddClientPeer(seedClient)
	}
	completion, _ := waitForSwarmCompletion(t, leecherTorrents, scenario.Pieces, start, scenario.Timeout)
	if len(completion) != len(leecherTorrents) {
		t.Fatalf("seed choker transfer incomplete: %+v", completion)
	}
	seedClient.rLock()
	rounds := seedTorrent.seedChoker.rounds
	selections := seedTorrent.seedChoker.selections
	seedClient.rUnlock()
	if rounds == 0 || selections == 0 {
		t.Fatalf("seed choker did not run: rounds=%d selections=%d", rounds, selections)
	}
}
