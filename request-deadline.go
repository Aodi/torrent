package torrent

import "time"

func requestDeadlineExpired(now, issuedAt time.Time, timeout time.Duration) bool {
	return timeout > 0 && !issuedAt.IsZero() && now.Sub(issuedAt) >= timeout
}

func (me requestState) holderIssuedAt(peer *PeerConn) (time.Time, bool) {
	if peer == nil {
		return time.Time{}, false
	}
	if me.holders != nil {
		when, ok := me.holders[peer]
		return when, ok
	}
	if me.peer.Value() == peer {
		return me.when, true
	}
	return time.Time{}, false
}

// expiredRequestIndexes returns requests held by peer whose issue time is older than timeout.
// Requests are not expired while the peer is choking us. This preserves the existing behavior for
// the Fast Extension, where requests may remain outstanding until the peer unchokes again.
func (t *Torrent) expiredRequestIndexes(peer *PeerConn, now time.Time, timeout time.Duration) []RequestIndex {
	if peer == nil || timeout <= 0 || peer.wireState == nil || peer.wireState.PeerChoking() {
		return nil
	}
	var expired []RequestIndex
	for req := range peer.requestIndexes().Requests.IterateBitmapSnapshot {
		state, ok := t.requestState[req]
		if !ok {
			continue
		}
		issuedAt, ok := state.holderIssuedAt(peer)
		if ok && requestDeadlineExpired(now, issuedAt, timeout) {
			expired = append(expired, req)
		}
	}
	return expired
}

func (t *Torrent) nextRequestExpiry(peer *PeerConn) (time.Time, bool) {
	if peer == nil {
		return time.Time{}, false
	}
	var earliest time.Time
	for req := range peer.requestIndexes().Requests.IterateBitmapSnapshot {
		state, ok := t.requestState[req]
		if !ok {
			continue
		}
		issuedAt, ok := state.holderIssuedAt(peer)
		if !ok || issuedAt.IsZero() {
			continue
		}
		if earliest.IsZero() || issuedAt.Before(earliest) {
			earliest = issuedAt
		}
	}
	return earliest, !earliest.IsZero()
}
