package torrent

import (
	"bytes"
	"cmp"
	"sort"
	"time"
)

// SeedChokerMode selects how a seeding torrent allocates upload slots.
type SeedChokerMode uint8

const (
	SeedChokerRoundRobin SeedChokerMode = iota
	SeedChokerAntiLeech
	SeedChokerFastestUpload
	SeedChokerReciprocal
	SeedChokerRoleAware
)

// SeedChokerConfig controls seed-wide upload slot allocation.
type SeedChokerConfig struct {
	Enabled            bool
	Mode               SeedChokerMode
	UploadSlots        int
	OptimisticSlots    int
	RoundInterval      time.Duration
	MinimumServiceTime time.Duration
	PieceQuota         int
}

// DefaultSeedChokerConfig returns the conservative, disabled default.
func DefaultSeedChokerConfig() SeedChokerConfig {
	return SeedChokerConfig{
		Mode:               SeedChokerRoundRobin,
		UploadSlots:        8,
		OptimisticSlots:    1,
		RoundInterval:      10 * time.Second,
		MinimumServiceTime: time.Minute,
		PieceQuota:         20,
	}
}

type seedChokerPeer struct {
	ID                    PeerID
	Interested            bool
	Seed                  bool
	Priority              int
	Unchoked              bool
	UploadedSinceUnchoke  int64
	UploadedInLastRound   int64
	DownloadedInLastRound int64
	TotalUploaded         int64
	PiecesHeld            int
	LastUnchokedAt        time.Time
	LastOptimisticAt      time.Time
}

type seedChokerDecision struct {
	ID         PeerID
	Optimistic bool
	Reason     string
}

type seedChokerPlanner struct {
	config SeedChokerConfig
}

type seedChokerPeerState struct {
	lastUnchokedAt         time.Time
	lastOptimisticAt       time.Time
	lastObservedUploaded   int64
	lastObservedDownloaded int64
	uploadedAtUnchoke      int64
}

type seedChokerState struct {
	lastPlan   time.Time
	selected   map[PeerID]seedChokerDecision
	peerStates map[PeerID]*seedChokerPeerState
	timer      *time.Timer
	rounds     int
	selections int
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
	interested := make([]seedChokerPeer, 0, len(peers))
	for _, peer := range peers {
		if peer.Seed {
			continue
		}
		eligible = append(eligible, peer)
		if peer.Interested {
			interested = append(interested, peer)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	optimisticLimit := config.OptimisticSlots
	if len(interested) == 0 {
		// Some peers only become interested after the seed's first unchoke. Use the
		// normal slot budget to bootstrap them instead of opening one slot per round.
		optimisticLimit = config.UploadSlots
	}
	optimisticSlots := min(optimisticLimit, len(eligible))
	regularSlots := min(max(0, config.UploadSlots-optimisticSlots), len(interested))
	sortSeedChokerPeers(interested, config, now, pieceLength, torrentSize)

	decisions := make([]seedChokerDecision, 0, config.UploadSlots)
	selected := make(map[PeerID]struct{}, config.UploadSlots)
	for _, peer := range interested[:regularSlots] {
		decisions = append(decisions, seedChokerDecision{
			ID:     peer.ID,
			Reason: config.Mode.reason(),
		})
		selected[peer.ID] = struct{}{}
	}
	remaining := make([]seedChokerPeer, 0, len(eligible)-len(decisions))
	for _, peer := range eligible {
		if _, ok := selected[peer.ID]; !ok {
			remaining = append(remaining, peer)
		}
	}
	sort.Slice(remaining, func(i, j int) bool {
		return seedChokerOptimisticLess(remaining[i], remaining[j])
	})
	for _, peer := range remaining[:min(optimisticSlots, len(remaining))] {
		decisions = append(decisions, seedChokerDecision{
			ID:         peer.ID,
			Optimistic: true,
			Reason:     "optimistic",
		})
	}
	return decisions
}

func (me SeedChokerConfig) normalized() SeedChokerConfig {
	if me.UploadSlots <= 0 {
		me.UploadSlots = 8
	}
	if me.OptimisticSlots < 0 {
		me.OptimisticSlots = 0
	}
	if me.OptimisticSlots > me.UploadSlots {
		me.OptimisticSlots = me.UploadSlots
	}
	if me.PieceQuota <= 0 {
		me.PieceQuota = 20
	}
	if me.RoundInterval <= 0 {
		me.RoundInterval = 10 * time.Second
	}
	if me.Mode > SeedChokerRoleAware {
		me.Mode = SeedChokerRoundRobin
	}
	return me
}

func (me SeedChokerMode) reason() string {
	switch me {
	case SeedChokerAntiLeech:
		return "anti-leech"
	case SeedChokerFastestUpload:
		return "fastest-upload"
	case SeedChokerReciprocal:
		return "reciprocal"
	case SeedChokerRoleAware:
		return "role-aware"
	default:
		return "round-robin"
	}
}

// String returns the configuration name for the choking mode.
func (me SeedChokerMode) String() string {
	return me.reason()
}

func sortSeedChokerPeers(
	peers []seedChokerPeer,
	config SeedChokerConfig,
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
		case SeedChokerAntiLeech:
			if n := cmp.Compare(
				seedChokerAntiLeechScore(left, pieceLength, torrentSize),
				seedChokerAntiLeechScore(right, pieceLength, torrentSize),
			); n != 0 {
				return n > 0
			}
		case SeedChokerFastestUpload:
			if n := cmp.Compare(right.UploadedInLastRound, left.UploadedInLastRound); n != 0 {
				return n < 0
			}
		case SeedChokerReciprocal:
			leftQuotaComplete := seedChokerQuotaComplete(left, config, now, pieceLength)
			rightQuotaComplete := seedChokerQuotaComplete(right, config, now, pieceLength)
			if leftQuotaComplete != rightQuotaComplete {
				return !leftQuotaComplete
			}
			if n := cmp.Compare(right.DownloadedInLastRound, left.DownloadedInLastRound); n != 0 {
				return n < 0
			}
			if left.Unchoked != right.Unchoked {
				return left.Unchoked
			}
			if n := cmp.Compare(left.PiecesHeld, right.PiecesHeld); n != 0 {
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
	config SeedChokerConfig,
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

// seedChokerAllowsUpload is called under the Client lock from PeerConn.uploadAllowed.
func (t *Torrent) seedChokerAllowsUpload(conn *PeerConn) bool {
	config := t.effectiveUploadChokerConfig()
	if !config.Enabled {
		return true
	}
	now := time.Now()
	if t.seedChoker.refreshLocked(t, config, now) {
		for other := range t.conns {
			other.tickleWriter()
		}
	}
	t.seedChoker.scheduleLocked(t, config, now)
	_, ok := t.seedChoker.selected[conn.PeerID]
	return ok
}

func (t *Torrent) effectiveUploadChokerConfig() SeedChokerConfig {
	if t.cl == nil || t.cl.config == nil {
		return SeedChokerConfig{}
	}
	var config SeedChokerConfig
	if t.cl.config.UploadChoker.Enabled {
		config = t.cl.config.UploadChoker
	} else if t.seeding() {
		config = t.cl.config.SeedChoker
	} else {
		return SeedChokerConfig{}
	}
	config = config.normalized()
	if config.Mode == SeedChokerRoleAware {
		if t.seeding() {
			config.Mode = SeedChokerRoundRobin
		} else {
			config.Mode = SeedChokerReciprocal
		}
	}
	return config
}

func (t *Torrent) seedChokerTimerFired() {
	t.cl.lock()
	defer t.cl.unlock()
	config := t.effectiveUploadChokerConfig()
	if t.closed.IsSet() || !config.Enabled {
		return
	}
	now := time.Now()
	if t.seedChoker.refreshLocked(t, config, now) {
		for conn := range t.conns {
			conn.tickleWriter()
		}
	}
	t.seedChoker.scheduleLocked(t, config, now)
}

func (me *seedChokerState) scheduleLocked(
	t *Torrent,
	config SeedChokerConfig,
	now time.Time,
) {
	if !config.Enabled {
		if me.timer != nil {
			me.timer.Stop()
		}
		return
	}
	delay := config.RoundInterval
	if !me.lastPlan.IsZero() {
		delay -= now.Sub(me.lastPlan)
	}
	delay = max(delay, time.Millisecond)
	if me.timer == nil {
		me.timer = time.AfterFunc(delay, t.seedChokerTimerFired)
	} else {
		me.timer.Reset(delay)
	}
}

func (me *seedChokerState) refreshLocked(
	t *Torrent,
	config SeedChokerConfig,
	now time.Time,
) bool {
	if !config.Enabled {
		changed := len(me.selected) != 0
		me.selected = nil
		me.lastPlan = time.Time{}
		return changed
	}
	if !t.haveInfo() {
		return false
	}
	if !me.lastPlan.IsZero() && now.Sub(me.lastPlan) < config.RoundInterval {
		return false
	}
	if me.peerStates == nil {
		me.peerStates = make(map[PeerID]*seedChokerPeerState)
	}
	peers := make([]seedChokerPeer, 0, len(t.conns))
	active := make(map[PeerID]struct{}, len(t.conns))
	for conn := range t.conns {
		if conn.closed.IsSet() || conn.wireState == nil || conn.PeerID == (PeerID{}) {
			continue
		}
		state := me.peerStates[conn.PeerID]
		if state == nil {
			stats := conn._stats.Copy()
			state = &seedChokerPeerState{lastObservedDownloaded: stats.BytesReadUsefulData.Int64()}
			me.peerStates[conn.PeerID] = state
		}
		stats := conn._stats.Copy()
		totalUploaded := stats.BytesWrittenData.Int64()
		totalDownloaded := stats.BytesReadUsefulData.Int64()
		uploadedInLastRound := max(int64(0), totalUploaded-state.lastObservedUploaded)
		downloadedInLastRound := max(int64(0), totalDownloaded-state.lastObservedDownloaded)
		state.lastObservedUploaded = totalUploaded
		state.lastObservedDownloaded = totalDownloaded
		allPieces, knownAllPieces := conn.peerHasAllPieces()
		unchoked := !conn.wireState.Choking()
		if state.lastUnchokedAt.IsZero() {
			state.uploadedAtUnchoke = totalUploaded
			if unchoked {
				state.lastUnchokedAt = now
			}
		}
		active[conn.PeerID] = struct{}{}
		peers = append(peers, seedChokerPeer{
			ID:                    conn.PeerID,
			Interested:            conn.wireState.PeerInterested(),
			Seed:                  knownAllPieces && allPieces,
			Unchoked:              unchoked,
			UploadedSinceUnchoke:  max(int64(0), totalUploaded-state.uploadedAtUnchoke),
			UploadedInLastRound:   uploadedInLastRound,
			DownloadedInLastRound: downloadedInLastRound,
			TotalUploaded:         totalUploaded,
			PiecesHeld:            conn.wireState.RemotePieceCount(t.numPiecesOption()),
			LastUnchokedAt:        state.lastUnchokedAt,
			LastOptimisticAt:      state.lastOptimisticAt,
		})
	}
	for peerID := range me.peerStates {
		if _, ok := active[peerID]; !ok {
			delete(me.peerStates, peerID)
		}
	}
	return me.update(peers, config, now, t.info.PieceLength, t.length())
}

func (me *seedChokerState) update(
	peers []seedChokerPeer,
	config SeedChokerConfig,
	now time.Time,
	pieceLength int64,
	torrentSize int64,
) bool {
	config = config.normalized()
	if !config.Enabled {
		changed := len(me.selected) != 0
		me.selected = nil
		me.lastPlan = time.Time{}
		return changed
	}
	if !hasEligibleSeedChokerPeer(peers) {
		changed := len(me.selected) != 0
		me.selected = nil
		me.lastPlan = time.Time{}
		return changed
	}
	if !me.lastPlan.IsZero() && now.Sub(me.lastPlan) < config.RoundInterval {
		return false
	}
	if me.peerStates == nil {
		me.peerStates = make(map[PeerID]*seedChokerPeerState)
	}
	decisions := (seedChokerPlanner{config: config}).plan(
		peers,
		now,
		pieceLength,
		torrentSize,
	)
	me.rounds++
	me.selections += len(decisions)
	peerByID := make(map[PeerID]seedChokerPeer, len(peers))
	for _, peer := range peers {
		peerByID[peer.ID] = peer
	}
	next := make(map[PeerID]seedChokerDecision, len(decisions))
	for _, decision := range decisions {
		next[decision.ID] = decision
		state := me.peerStates[decision.ID]
		if state == nil {
			state = new(seedChokerPeerState)
			me.peerStates[decision.ID] = state
		}
		if _, wasSelected := me.selected[decision.ID]; !wasSelected {
			state.lastUnchokedAt = now
			state.uploadedAtUnchoke = peerByID[decision.ID].TotalUploaded
		}
		if decision.Optimistic {
			state.lastOptimisticAt = now
		}
	}
	changed := !sameSeedChokerDecisions(me.selected, next)
	me.selected = next
	me.lastPlan = now
	return changed
}

func hasEligibleSeedChokerPeer(peers []seedChokerPeer) bool {
	for _, peer := range peers {
		if !peer.Seed {
			return true
		}
	}
	return false
}

func sameSeedChokerDecisions(
	left map[PeerID]seedChokerDecision,
	right map[PeerID]seedChokerDecision,
) bool {
	if len(left) != len(right) {
		return false
	}
	for id, leftDecision := range left {
		rightDecision, ok := right[id]
		if !ok || leftDecision.Optimistic != rightDecision.Optimistic {
			return false
		}
	}
	return true
}

func abs64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}
