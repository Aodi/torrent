package torrent

import (
	"errors"
	"sort"
)

// SuperSeedingConfig controls experimental initial-seeding behavior.
type SuperSeedingConfig struct {
	PiecesPerPeer    int
	ExitReplicaPeers int
}

// DefaultSuperSeedingConfig returns the conventional two-piece initial-seeding mode.
func DefaultSuperSeedingConfig() SuperSeedingConfig {
	return SuperSeedingConfig{
		PiecesPerPeer:    2,
		ExitReplicaPeers: 3,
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
	return me
}

// SuperSeeding returns whether initial/super seeding is enabled for this Torrent.
func (t *Torrent) SuperSeeding() bool {
	t.cl.rLock()
	defer t.cl.rUnlock()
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
	for conn := range t.conns {
		t.assignSuperSeedPiecesLocked(conn)
	}
	return nil
}

// StopSuperSeeding disables initial seeding and advertises the remaining pieces.
func (t *Torrent) StopSuperSeeding() {
	t.cl.lock()
	defer t.cl.unlock()
	t.stopSuperSeedingLocked()
}

func (t *Torrent) stopSuperSeedingLocked() {
	if !t.superSeeding {
		return
	}
	t.superSeeding = false
	for conn := range t.conns {
		if conn.closed.IsSet() || conn.wireState == nil {
			continue
		}
		conn.superSeedPieces = nil
		for piece := pieceIndex(0); piece < t.numPieces(); piece++ {
			conn.have(piece)
		}
	}
}

func (t *Torrent) assignSuperSeedPiecesLocked(conn *PeerConn) {
	if !t.superSeeding || conn.closed.IsSet() || conn.wireState == nil {
		return
	}
	config := t.superSeedingConfig.normalized()
	if conn.superSeedPieces == nil {
		conn.superSeedPieces = make(map[pieceIndex]struct{}, config.PiecesPerPeer)
	}
	remaining := config.PiecesPerPeer - len(conn.superSeedPieces)
	if remaining <= 0 || !t.haveInfo() {
		return
	}
	availability := make([]int, t.numPieces())
	peerHas := make([]bool, t.numPieces())
	assigned := make(map[pieceIndex]struct{})
	for piece := pieceIndex(0); piece < t.numPieces(); piece++ {
		availability[piece] = int(t.piece(piece).availability())
		peerHas[piece] = conn.peerHasPiece(piece)
	}
	for piece := range conn.superSeedPieces {
		peerHas[piece] = true
	}
	for other := range t.conns {
		for piece := range other.superSeedPieces {
			assigned[piece] = struct{}{}
		}
	}
	selected := selectSuperSeedPieces(availability, peerHas, assigned, remaining)
	for _, piece := range selected {
		conn.superSeedPieces[piece] = struct{}{}
		conn.have(piece)
	}
}

func selectSuperSeedPieces(
	availability []int,
	peerHas []bool,
	assigned map[pieceIndex]struct{},
	count int,
) []pieceIndex {
	if count <= 0 {
		return nil
	}
	candidates := make([]pieceIndex, 0, len(availability))
	for piece := range availability {
		if piece < len(peerHas) && !peerHas[piece] {
			candidates = append(candidates, pieceIndex(piece))
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		_, aAssigned := assigned[a]
		_, bAssigned := assigned[b]
		if aAssigned != bAssigned {
			return !aAssigned
		}
		if availability[a] != availability[b] {
			return availability[a] < availability[b]
		}
		return a < b
	})
	return candidates[:min(count, len(candidates))]
}

func (t *Torrent) superSeedAllowsPiece(conn *PeerConn, piece pieceIndex) bool {
	if !t.superSeeding {
		return true
	}
	_, ok := conn.superSeedPieces[piece]
	return ok
}

func (t *Torrent) refreshSuperSeedAssignmentsLocked(conn *PeerConn) {
	if !t.superSeeding {
		return
	}
	for piece := range conn.superSeedPieces {
		if conn.peerHasPiece(piece) {
			delete(conn.superSeedPieces, piece)
		}
	}
	if t.replicaSeedCountLocked() >= t.superSeedingConfig.normalized().ExitReplicaPeers &&
		t.superSeedingConfig.ExitReplicaPeers > 0 {
		t.stopSuperSeedingLocked()
		return
	}
	t.assignSuperSeedPiecesLocked(conn)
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
