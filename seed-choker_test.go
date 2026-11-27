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
	config := defaultSeedChokerConfig()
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
	planner := seedChokerPlanner{config: seedChokerConfig{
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
	planner := seedChokerPlanner{config: seedChokerConfig{
		Enabled:         true,
		UploadSlots:     2,
		OptimisticSlots: 0,
		Mode:            seedChokerAntiLeech,
	}}
	decisions := planner.plan(peers, now, 100, 1000)
	if got := seedChokerDecisionIDs(decisions); !reflect.DeepEqual(got, []byte{1, 3}) {
		t.Fatalf("anti-leech selected peers = %v", got)
	}

	planner.config.Mode = seedChokerFastestUpload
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
	planner := seedChokerPlanner{config: seedChokerConfig{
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

func TestSeedChokerDeterministicTieBreak(t *testing.T) {
	now := time.Unix(1000, 0)
	planner := seedChokerPlanner{config: seedChokerConfig{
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
