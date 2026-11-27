package torrent

import (
	"bytes"
	"cmp"
	"sort"
	"time"
)

type seedChokerMode uint8

const (
	seedChokerRoundRobin seedChokerMode = iota
	seedChokerAntiLeech
	seedChokerFastestUpload
)

// seedChokerConfig is kept private until the upload path is wired to the planner.
type seedChokerConfig struct {
	Enabled            bool
	Mode               seedChokerMode
	UploadSlots        int
	OptimisticSlots    int
	MinimumServiceTime time.Duration
	PieceQuota         int
}

func defaultSeedChokerConfig() seedChokerConfig {
	return seedChokerConfig{
		Mode:               seedChokerRoundRobin,
		UploadSlots:        8,
		OptimisticSlots:    1,
		MinimumServiceTime: time.Minute,
		PieceQuota:         20,
	}
}

type seedChokerPeer struct {
	ID                   PeerID
	Interested           bool
	Seed                 bool
	Priority             int
	Unchoked             bool
	UploadedSinceUnchoke int64
	UploadedInLastRound  int64
	TotalUploaded        int64
	PiecesHeld           int
	LastUnchokedAt       time.Time
	LastOptimisticAt     time.Time
}

type seedChokerDecision struct {
	ID         PeerID
	Optimistic bool
	Reason     string
}

type seedChokerPlanner struct {
	config seedChokerConfig
}

func (me seedChokerPlanner) plan(
	peers []seedChokerPeer,
	now time.Time,
	pieceLength int64,
	torrentSize int64,
) []seedChokerDecision {
	config := me.config.normalized()
	if !config.Enabled {
		return nil
	}
	eligible := make([]seedChokerPeer, 0, len(peers))
	for _, peer := range peers {
		if peer.Interested && !peer.Seed {
			eligible = append(eligible, peer)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	slots := min(config.UploadSlots, len(eligible))
	optimisticSlots := min(config.OptimisticSlots, max(0, slots-1))
	regularSlots := slots - optimisticSlots
	sortSeedChokerPeers(eligible, config, now, pieceLength, torrentSize)

	decisions := make([]seedChokerDecision, 0, slots)
	selected := make(map[PeerID]struct{}, slots)
	for _, peer := range eligible[:regularSlots] {
		decisions = append(decisions, seedChokerDecision{
			ID:     peer.ID,
			Reason: config.Mode.reason(),
		})
		selected[peer.ID] = struct{}{}
	}
	remaining := eligible[regularSlots:]
	sort.Slice(remaining, func(i, j int) bool {
		return seedChokerOptimisticLess(remaining[i], remaining[j])
	})
	for _, peer := range remaining {
		if len(decisions) == slots {
			break
		}
		if _, ok := selected[peer.ID]; ok {
			continue
		}
		decisions = append(decisions, seedChokerDecision{
			ID:         peer.ID,
			Optimistic: true,
			Reason:     "optimistic",
		})
	}
	return decisions
}

func (me seedChokerConfig) normalized() seedChokerConfig {
	if me.UploadSlots <= 0 {
		me.UploadSlots = 8
	}
	if me.OptimisticSlots < 0 {
		me.OptimisticSlots = 0
	}
	if me.PieceQuota <= 0 {
		me.PieceQuota = 20
	}
	if me.Mode > seedChokerFastestUpload {
		me.Mode = seedChokerRoundRobin
	}
	return me
}

func (me seedChokerMode) reason() string {
	switch me {
	case seedChokerAntiLeech:
		return "anti-leech"
	case seedChokerFastestUpload:
		return "fastest-upload"
	default:
		return "round-robin"
	}
}

func sortSeedChokerPeers(
	peers []seedChokerPeer,
	config seedChokerConfig,
	now time.Time,
	pieceLength int64,
	torrentSize int64,
) {
	sort.Slice(peers, func(i, j int) bool {
		left, right := peers[i], peers[j]
		if n := cmp.Compare(right.Priority, left.Priority); n != 0 {
			return n < 0
		}
		switch config.Mode {
		case seedChokerAntiLeech:
			if n := cmp.Compare(
				seedChokerAntiLeechScore(left, pieceLength, torrentSize),
				seedChokerAntiLeechScore(right, pieceLength, torrentSize),
			); n != 0 {
				return n > 0
			}
		case seedChokerFastestUpload:
			if n := cmp.Compare(right.UploadedInLastRound, left.UploadedInLastRound); n != 0 {
				return n < 0
			}
		default:
			leftQuotaComplete := seedChokerQuotaComplete(left, config, now, pieceLength)
			rightQuotaComplete := seedChokerQuotaComplete(right, config, now, pieceLength)
			if leftQuotaComplete != rightQuotaComplete {
				return !leftQuotaComplete
			}
			if left.Unchoked != right.Unchoked {
				return left.Unchoked
			}
			if n := cmp.Compare(right.UploadedInLastRound, left.UploadedInLastRound); n != 0 {
				return n < 0
			}
		}
		if !left.LastUnchokedAt.Equal(right.LastUnchokedAt) {
			return left.LastUnchokedAt.Before(right.LastUnchokedAt)
		}
		return bytes.Compare(left.ID[:], right.ID[:]) < 0
	})
}

func seedChokerQuotaComplete(
	peer seedChokerPeer,
	config seedChokerConfig,
	now time.Time,
	pieceLength int64,
) bool {
	quotaBytes := pieceLength * int64(config.PieceQuota)
	return peer.Unchoked &&
		quotaBytes > 0 &&
		peer.UploadedSinceUnchoke > quotaBytes &&
		now.Sub(peer.LastUnchokedAt) >= config.MinimumServiceTime
}

func seedChokerAntiLeechScore(
	peer seedChokerPeer,
	pieceLength int64,
	torrentSize int64,
) int64 {
	if torrentSize <= 0 {
		return 0
	}
	half := torrentSize / 2
	given := min(peer.TotalUploaded, half)
	have := max(given, pieceLength*int64(peer.PiecesHeld))
	return abs64(have-half) * 2000 / torrentSize
}

func seedChokerOptimisticLess(left, right seedChokerPeer) bool {
	if !left.LastOptimisticAt.Equal(right.LastOptimisticAt) {
		return left.LastOptimisticAt.Before(right.LastOptimisticAt)
	}
	if !left.LastUnchokedAt.Equal(right.LastUnchokedAt) {
		return left.LastUnchokedAt.Before(right.LastUnchokedAt)
	}
	return bytes.Compare(left.ID[:], right.ID[:]) < 0
}

func abs64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}
