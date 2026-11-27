package torrent

import (
	"math"
	"time"
)

func requestStallExpired(
	now time.Time,
	progressAt time.Time,
	timeout time.Duration,
	hasOutstanding bool,
) bool {
	return hasOutstanding &&
		timeout > 0 &&
		!progressAt.IsZero() &&
		now.Sub(progressAt) >= timeout
}

func requestStallShouldCancel(
	now time.Time,
	progressAt time.Time,
	timeout time.Duration,
	hasOutstanding bool,
	peerChoking bool,
) bool {
	return !peerChoking && requestStallExpired(now, progressAt, timeout, hasOutstanding)
}

func (cn *PeerConn) initRequestStallTimer() {
	if cn.cl.config.RequestStallTimeout <= 0 {
		return
	}
	cn.requestStallTimer = newReleasedTimer(math.MaxInt64, cn.requestStallTimerFunc)
}

func (cn *PeerConn) requestStallTimerFunc() {
	cn.locker().Lock()
	defer cn.locker().Unlock()
	if cn.closed.IsSet() || cn.wireState == nil || cn.wireState.NumRequests() == 0 {
		cn.requestProgressAt = time.Time{}
		return
	}
	now := time.Now()
	timeout := cn.cl.config.RequestStallTimeout
	peerChoking := cn.wireState.PeerChoking()
	if peerChoking {
		// Preserve requests while choked. Fast-extension peers may serve them after a later
		// unchoke; cancelling here makes slot rotation thrash under a limited upload budget.
		cn.requestProgressAt = now
		cn.requestStallTimer.Reset(timeout)
		return
	}
	if !requestStallShouldCancel(now, cn.requestProgressAt, timeout, true, peerChoking) {
		cn.requestStallTimer.Reset(max(time.Millisecond, timeout-now.Sub(cn.requestProgressAt)))
		return
	}

	torrent.Add("request stall timeouts", 1)
	cn.t.requestStallTimeouts++
	cn.cancelAllRequests()
	cn.requestProgressAt = time.Time{}
	cn.t.iterPeers(func(p *Peer) {
		if p.isLowOnRequests() {
			p.onNeedUpdateRequests(peerUpdateRequestsRequestStallReason)
		}
	})
}

func (cn *PeerConn) armRequestStallTimerLocked() {
	timeout := cn.cl.config.RequestStallTimeout
	if timeout <= 0 || cn.requestStallTimer == nil || cn.wireState.NumRequests() == 0 {
		return
	}
	now := time.Now()
	if cn.requestProgressAt.IsZero() {
		cn.requestProgressAt = now
	}
	cn.requestStallTimer.Reset(max(time.Millisecond, timeout-now.Sub(cn.requestProgressAt)))
}

func (cn *PeerConn) noteRequestProgress() {
	if cn.cl.config.RequestStallTimeout <= 0 || cn.wireState == nil {
		return
	}
	if cn.wireState.NumRequests() == 0 {
		cn.requestProgressAt = time.Time{}
		return
	}
	cn.requestProgressAt = time.Now()
	cn.armRequestStallTimerLocked()
}

func (cn *PeerConn) noteRequestWithoutProgress() {
	if cn.wireState == nil || cn.wireState.NumRequests() != 0 {
		return
	}
	cn.requestProgressAt = time.Time{}
}
