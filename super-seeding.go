package torrent

import (
	"bytes"
	"errors"
	"sort"
	"time"

	pp "github.com/anacrolix/torrent/peer_protocol"
	typedRoaring "github.com/anacrolix/torrent/typed-roaring"
)

// SuperSeedingConfig controls experimental initial-seeding behavior.
type SuperSeedingConfig struct {
	PiecesPerPeer    int
	ExitReplicaPeers int
	LeaseTimeout     time.Duration
}

// DefaultSuperSeedingConfig returns the conventional two-piece initial-seeding mode.
func DefaultSuperSeedingConfig() SuperSeedingConfig {
	return SuperSeedingConfig{
		PiecesPerPeer:    2,
		ExitReplicaPeers: 3,
		LeaseTimeout:     30 * time.Second,
	}
}

func (me SuperSeedingConfig) normalized() SuperSeedingConfig {
	if me.PiecesPerPeer <= 0 {
		me.PiecesPerPeer = 2
	}
	if me.PiecesPerPeer > 8 {
		me.PiecesPerPeer = 8
	}
	if me.ExitReplicaPeers < 0 {
		me.ExitReplicaPeers = 0
	}
	if me.LeaseTimeout <= 0 {
		me.LeaseTimeout = 30 * time.Second
	}
	return me
}

// superSeedingState is the Torrent-wide allocator. A piece is assigned to at most one peer at a
// time and is removed from the available set after any peer reports having it.
type superSeedingState struct {
	available   typedRoaring.Bitmap[pieceIndex]
	assignments map[pieceIndex]*PeerConn
	holders     map[pieceIndex]int
	issued      typedRoaring.Bitmap[pieceIndex]
	issuedCount int
	timer       *time.Timer
	timerGen    uint64
}

func (me *superSeedingState) takeAvailable() (pieceIndex, bool) {
	if me.available.IsEmpty() {
		return 0, false
	}
	piece := pieceIndex(me.available.Minimum())
	me.available.Remove(piece)
	return piece, true
}

// SuperSeeding returns whether initial/super seeding is enabled for this Torrent.
func (t *Torrent) SuperSeeding() bool {
	t.rLockDomain()
	defer t.rUnlockDomain()
	return t.superSeeding
}

// StartSuperSeeding enables experimental initial seeding.
//
// It should be called before peers receive the seed's normal full bitfield. If a peer has already
// been told about the complete torrent, return an error rather than pretending to withhold pieces.
func (t *Torrent) StartSuperSeeding(config SuperSeedingConfig) error {
	t.cl.lock()
	defer t.cl.unlock()
	if t.closed.IsSet() {
		return errTorrentClosed
	}
	if !t.haveAllPieces() {
		return errors.New("super seeding requires a complete torrent")
	}
	for conn := range t.conns {
		if conn.wireState != nil && !conn.wireState.NoHavesAnnounced() {
			return errors.New("super seeding must start before peers are told the full bitfield")
		}
	}
	t.superSeeding = true
	t.superSeedingConfig = config.normalized()
	t.resetSuperSeedingStateLocked()
	now := time.Now()
	t.rebalanceSuperSeedingLocked(now)
	t.scheduleSuperSeedLeaseTimerLocked(now)
	return nil
}

// StopSuperSeeding disables initial seeding and advertises the remaining pieces.
func (t *Torrent) StopSuperSeeding() {
	t.cl.lock()
	defer t.cl.unlock()
	t.stopSuperSeedingLocked()
}

func (t *Torrent) resetSuperSeedingStateLocked() {
	state := &t.superSeedingState
	if state.timer != nil {
		state.timer.Stop()
	}
	state.timerGen++
	state.timer = nil
	state.available.Clear()
	state.available.AddRange(0, uint64(t.numPieces()))
	state.assignments = make(map[pieceIndex]*PeerConn)
	state.holders = make(map[pieceIndex]int)
	state.issued.Clear()
	state.issuedCount = 0
	for conn := range t.conns {
		conn.superSeedPendingHaves.Clear()
		if conn.wireState == nil {
			continue
		}
		for piece := pieceIndex(0); piece < t.numPieces(); piece++ {
			if conn.peerHasPiece(piece) {
				state.holders[piece]++
				state.available.Remove(piece)
			}
		}
	}
}

func (t *Torrent) stopSuperSeedingLocked() {
	if !t.superSeeding {
		return
	}
	t.superSeeding = false
	state := &t.superSeedingState
	if state.timer != nil {
		state.timer.Stop()
	}
	state.timer = nil
	state.timerGen++
	state.available.Clear()
	state.assignments = nil
	state.holders = nil
	state.issued.Clear()
	state.issuedCount = 0

	for conn := range t.conns {
		conn.superSeedPieces = nil
		conn.superSeedLeaseBlockedUntil = time.Time{}
		conn.superSeedPendingHaves.Clear()
		if conn.closed.IsSet() || conn.wireState == nil {
			continue
		}
		if conn.fastEnabled() {
			conn.write(pp.Message{Type: pp.HaveAll})
			conn.wireState.SentHaveAll(int(t.numPieces()))
			continue
		}
		conn.superSeedPendingHaves = t._completedPieces.Clone()
		conn.tickleWriter()
	}
}

func (t *Torrent) superSeedPeerOrderLocked(now time.Time) []*PeerConn {
	peers := make([]*PeerConn, 0, len(t.conns))
	for conn := range t.conns {
		if conn.closed.IsSet() || conn.wireState == nil {
			continue
		}
		peers = append(peers, conn)
	}
	sort.SliceStable(peers, func(i, j int) bool {
		left, right := peers[i], peers[j]
		leftInterested := left.wireState.PeerInterested()
		rightInterested := right.wireState.PeerInterested()
		if leftInterested != rightInterested {
			return leftInterested
		}
		leftBlocked := now.Before(left.superSeedLeaseBlockedUntil)
		rightBlocked := now.Before(right.superSeedLeaseBlockedUntil)
		if leftBlocked != rightBlocked {
			return !leftBlocked
		}
		if len(left.superSeedPieces) != len(right.superSeedPieces) {
			return len(left.superSeedPieces) < len(right.superSeedPieces)
		}
		return bytes.Compare(left.PeerID[:], right.PeerID[:]) < 0
	})
	return peers
}

func (t *Torrent) rebalanceSuperSeedingLocked(now time.Time) {
	if !t.superSeeding {
		return
	}
	for _, conn := range t.superSeedPeerOrderLocked(now) {
		if now.Before(conn.superSeedLeaseBlockedUntil) {
			continue
		}
		t.assignSuperSeedPiecesLocked(conn, now)
	}
}

func (t *Torrent) assignSuperSeedPiecesLocked(conn *PeerConn, now time.Time) {
	if !t.superSeeding || conn.closed.IsSet() || conn.wireState == nil {
		return
	}
	config := t.superSeedingConfig.normalized()
	if conn.superSeedPieces == nil {
		conn.superSeedPieces = make(map[pieceIndex]time.Time, config.PiecesPerPeer)
	}
	remaining := config.PiecesPerPeer - len(conn.superSeedPieces)
	if remaining <= 0 || !t.haveInfo() {
		return
	}
	state := &t.superSeedingState
	for remaining > 0 {
		piece, ok := state.takeAvailable()
		if !ok {
			break
		}
		if conn.peerHasPiece(piece) {
			t.superSeedPieceGainedLocked(piece)
			continue
		}
		state.assignments[piece] = conn
		conn.superSeedPieces[piece] = now
		if state.issued.CheckedAdd(piece) {
			state.issuedCount++
		}
		conn.have(piece)
		remaining--
	}
	if state.issuedCount >= t.superSeedBootstrapTargetLocked() {
		t.stopSuperSeedingLocked()
	}
}

func (t *Torrent) superSeedAllowsPiece(conn *PeerConn, piece pieceIndex) bool {
	if !t.superSeeding {
		return true
	}
	return t.superSeedingState.assignments[piece] == conn
}

func (t *Torrent) releaseSuperSeedAssignmentLocked(conn *PeerConn, piece pieceIndex, requeue bool) {
	if conn != nil {
		delete(conn.superSeedPieces, piece)
	}
	state := &t.superSeedingState
	if owner := state.assignments[piece]; owner != nil {
		delete(owner.superSeedPieces, piece)
		delete(state.assignments, piece)
	}
	if requeue && state.holders[piece] == 0 {
		state.available.Add(piece)
	}
}

func (t *Torrent) releaseSuperSeedPeerAssignmentsLocked(conn *PeerConn, requeue bool) {
	if conn == nil || !t.superSeeding {
		return
	}
	for piece := range conn.superSeedPieces {
		t.releaseSuperSeedAssignmentLocked(conn, piece, requeue)
	}
	conn.superSeedPieces = nil
}

func (t *Torrent) superSeedPieceGainedLocked(piece pieceIndex) {
	if !t.superSeeding {
		return
	}
	state := &t.superSeedingState
	state.holders[piece]++
	state.available.Remove(piece)
	if owner := state.assignments[piece]; owner != nil {
		delete(owner.superSeedPieces, piece)
		delete(state.assignments, piece)
	}
}

func (t *Torrent) superSeedPieceLostLocked(piece pieceIndex) {
	if !t.superSeeding {
		return
	}
	state := &t.superSeedingState
	holders := state.holders[piece]
	if holders <= 1 {
		delete(state.holders, piece)
		if state.assignments[piece] == nil {
			state.available.Add(piece)
		}
		return
	}
	state.holders[piece] = holders - 1
}

func (t *Torrent) refreshSuperSeedAssignmentsLocked(conn *PeerConn) {
	if !t.superSeeding {
		return
	}
	now := time.Now()
	if len(t.superSeedingState.holders) >= t.superSeedBootstrapTargetLocked() {
		t.stopSuperSeedingLocked()
		return
	}
	if t.superSeedingState.available.IsEmpty() && len(t.superSeedingState.assignments) == 0 {
		t.stopSuperSeedingLocked()
		return
	}
	if t.replicaSeedCountLocked() >= t.superSeedingConfig.normalized().ExitReplicaPeers &&
		t.superSeedingConfig.ExitReplicaPeers > 0 {
		t.stopSuperSeedingLocked()
		return
	}
	t.rebalanceSuperSeedingLocked(now)
	t.scheduleSuperSeedLeaseTimerLocked(now)
}

func (t *Torrent) superSeedBootstrapTargetLocked() int {
	pieces := int(t.numPieces())
	if pieces <= 0 {
		return 0
	}
	peers := t.maxEstablishedConns
	if peers <= 0 {
		peers = len(t.conns)
	}
	if peers <= 0 {
		return pieces
	}
	target := t.superSeedingConfig.normalized().PiecesPerPeer * peers
	return min(max(target, 1), pieces)
}

func (t *Torrent) superSeedPeerInterestedLocked(conn *PeerConn, interested bool) {
	if !t.superSeeding || conn == nil {
		return
	}
	now := time.Now()
	if interested {
		conn.superSeedLeaseBlockedUntil = time.Time{}
	} else {
		t.releaseSuperSeedPeerAssignmentsLocked(conn, true)
	}
	t.rebalanceSuperSeedingLocked(now)
	t.scheduleSuperSeedLeaseTimerLocked(now)
}

func (t *Torrent) superSeedPeerDisconnectedLocked(conn *PeerConn) {
	if !t.superSeeding || conn == nil {
		return
	}
	t.releaseSuperSeedPeerAssignmentsLocked(conn, true)
	if conn.wireState != nil {
		for piece := pieceIndex(0); piece < t.numPieces(); piece++ {
			if conn.peerHasPiece(piece) {
				t.superSeedPieceLostLocked(piece)
			}
		}
	}
	now := time.Now()
	t.rebalanceSuperSeedingLocked(now)
	t.scheduleSuperSeedLeaseTimerLocked(now)
}

func (t *Torrent) scheduleSuperSeedLeaseTimerLocked(now time.Time) {
	if !t.superSeeding {
		return
	}
	state := &t.superSeedingState
	if state.timer != nil {
		state.timer.Stop()
		state.timer = nil
	}
	// Invalidate callbacks that have already fired, even if no replacement is needed.
	state.timerGen++
	leaseTimeout := t.superSeedingConfig.normalized().LeaseTimeout
	var earliest time.Time
	for piece, conn := range state.assignments {
		assignedAt, ok := conn.superSeedPieces[piece]
		if !ok {
			continue
		}
		expiry := assignedAt.Add(leaseTimeout)
		if earliest.IsZero() || expiry.Before(earliest) {
			earliest = expiry
		}
	}
	// A lease can expire on every peer at once. With no assignments remaining, the
	// cooldown itself must wake the allocator; no peer event is guaranteed to arrive.
	if !state.available.IsEmpty() {
		for conn := range t.conns {
			if conn.closed.IsSet() || conn.wireState == nil ||
				len(conn.superSeedPieces) >= t.superSeedingConfig.normalized().PiecesPerPeer {
				continue
			}
			expiry := conn.superSeedLeaseBlockedUntil
			if expiry.After(now) && (earliest.IsZero() || expiry.Before(earliest)) {
				earliest = expiry
			}
		}
	}
	if earliest.IsZero() {
		return
	}
	generation := state.timerGen
	delay := max(earliest.Sub(now), time.Millisecond)
	state.timer = time.AfterFunc(delay, func() {
		t.superSeedLeaseTimerFired(generation)
	})
}

func (t *Torrent) superSeedLeaseTimerFired(generation uint64) {
	t.cl.lock()
	defer t.cl.unlock()
	if !t.superSeeding || t.closed.IsSet() || t.superSeedingState.timerGen != generation {
		return
	}
	t.superSeedingState.timer = nil
	now := time.Now()
	leaseTimeout := t.superSeedingConfig.normalized().LeaseTimeout
	for piece, conn := range t.superSeedingState.assignments {
		assignedAt, ok := conn.superSeedPieces[piece]
		if !ok || now.Sub(assignedAt) < leaseTimeout {
			continue
		}
		conn.superSeedLeaseBlockedUntil = now.Add(leaseTimeout)
		t.releaseSuperSeedAssignmentLocked(conn, piece, true)
	}
	// Also rebalance on cooldown-only wakeups, when no assignment has expired.
	t.rebalanceSuperSeedingLocked(now)
	t.scheduleSuperSeedLeaseTimerLocked(now)
}

func (t *Torrent) replicaSeedCountLocked() int {
	count := 0
	for conn := range t.conns {
		if all, known := conn.peerHasAllPieces(); all && known {
			count++
		}
	}
	return count
}
