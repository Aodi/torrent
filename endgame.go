package torrent

import (
	"time"
	"weak"
)

// EndgameConfig controls bounded duplicate requests for the final blocks of a torrent.
type EndgameConfig struct {
	Enabled          bool
	ThresholdBytes   int64
	MaxPeersPerBlock int
	DuplicateGrace   time.Duration
}

// DefaultEndgameConfig returns the conservative, disabled default.
func DefaultEndgameConfig() EndgameConfig {
	return EndgameConfig{
		ThresholdBytes:   4 << 20,
		MaxPeersPerBlock: 2,
		DuplicateGrace:   250 * time.Millisecond,
	}
}

func (me EndgameConfig) normalized() EndgameConfig {
	if me.ThresholdBytes <= 0 {
		me.ThresholdBytes = 4 << 20
	}
	if me.MaxPeersPerBlock < 2 {
		me.MaxPeersPerBlock = 2
	}
	if me.DuplicateGrace < 0 {
		me.DuplicateGrace = 0
	}
	return me
}

func (me EndgameConfig) canDuplicate(
	remainingBytes int64,
	holderCount int,
	age time.Duration,
) bool {
	me = me.normalized()
	return me.Enabled &&
		remainingBytes <= me.ThresholdBytes &&
		holderCount < me.MaxPeersPerBlock &&
		age >= me.DuplicateGrace
}

func (me requestState) holderCount() int {
	if len(me.holders) == 0 {
		if me.peer.Value() != nil {
			return 1
		}
		return 0
	}
	return len(me.holders)
}

func (me requestState) hasHolder(peer *PeerConn) bool {
	if me.holders == nil {
		return me.peer.Value() == peer
	}
	_, ok := me.holders[peer]
	return ok
}

func (me *requestState) addHolder(peer *PeerConn, now time.Time) {
	if me.holders == nil {
		me.holders = make(map[*PeerConn]time.Time)
		if primary := me.peer.Value(); primary != nil {
			me.holders[primary] = me.when
		}
	}
	me.holders[peer] = now
}

func (t *Torrent) endgameDuplicateAllowed(peer *PeerConn, req RequestIndex, now time.Time) bool {
	config := t.cl.config.Endgame.normalized()
	if !config.Enabled || !t.endgameActiveLocked() {
		return false
	}
	state, ok := t.requestState[req]
	if !ok || state.hasHolder(peer) {
		return false
	}
	return config.canDuplicate(
		t.bytesMissingLocked(),
		state.holderCount(),
		now.Sub(state.when),
	)
}

func (t *Torrent) endgameActiveLocked() bool {
	config := t.cl.config.Endgame.normalized()
	return config.Enabled &&
		t.haveInfo() &&
		len(t.requestState) != 0 &&
		t.bytesMissingLocked() <= config.ThresholdBytes
}

// removeRequestHolder removes a connection from request ownership. Duplicate holders leave the
// primary request in place. Removing the primary promotes the oldest duplicate holder.
func (t *Torrent) removeRequestHolder(req RequestIndex, peer *PeerConn) {
	state, ok := t.requestState[req]
	if !ok {
		panic("request state missing")
	}
	if state.holders == nil {
		if state.peer.Value() != peer {
			panic("only one peer should own the request")
		}
		delete(t.requestState, req)
		t.updateStartupPieceRequests(req, -1)
		return
	}
	if _, ok := state.holders[peer]; !ok {
		panic("connection is not a request holder")
	}
	delete(state.holders, peer)
	if len(state.holders) == 0 {
		delete(t.requestState, req)
		t.updateStartupPieceRequests(req, -1)
		return
	}
	if state.peer.Value() == peer {
		var nextPeer *PeerConn
		var nextWhen time.Time
		for holder, when := range state.holders {
			if nextPeer == nil || when.Before(nextWhen) {
				nextPeer, nextWhen = holder, when
			}
		}
		state.peer = weak.Make(nextPeer)
		state.when = nextWhen
		t.requestState[req] = state
	}
}

// cancelOtherRequestHolders stops duplicate requests after one holder supplies the block.
func (t *Torrent) cancelOtherRequestHolders(req RequestIndex, winner *PeerConn) {
	state, ok := t.requestState[req]
	if !ok {
		return
	}
	holders := make([]*PeerConn, 0, len(state.holders))
	for holder := range state.holders {
		if holder != winner {
			holders = append(holders, holder)
		}
	}
	for _, holder := range holders {
		if holder.closed.IsSet() || holder.wireState == nil {
			continue
		}
		if holder.requestIndexes().Requests.Contains(req) {
			holder.cancel(req)
		}
	}
}
