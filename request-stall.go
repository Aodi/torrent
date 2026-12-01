package torrent

import (
	"math"
	"time"
)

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
		return
	}
	now := time.Now()
	timeout := cn.cl.config.RequestStallTimeout
	if cn.wireState.PeerChoking() {
		// Fast-extension peers may serve preserved requests after a later unchoke. Expiry resumes
		// once the peer unchokes and rearms the timer from the per-request issue times.
		cn.requestStallTimer.Reset(timeout)
		return
	}
	expired := cn.t.expiredRequestIndexes(cn, now, timeout)
	if len(expired) != 0 {
		cn.setRequestSnubbedLocked(true)
		torrent.Add("request stall timeouts", int64(len(expired)))
		cn.t.requestStallTimeouts += len(expired)
		for _, req := range expired {
			if cn.requestIndexes().Requests.Contains(req) {
				cn.cancel(req)
			}
		}
		for p := range cn.t.conns {
			if p.isLowOnRequests() {
				p.onNeedUpdateRequests(peerUpdateRequestsRequestStallReason)
			}
		}
	}
	cn.armRequestStallTimerLocked()
}

func (cn *PeerConn) armRequestStallTimerLocked() {
	timeout := cn.cl.config.RequestStallTimeout
	if timeout <= 0 || cn.requestStallTimer == nil {
		return
	}
	if cn.wireState == nil || cn.wireState.NumRequests() == 0 {
		if cn.requestStallTimer != nil {
			cn.requestStallTimer.Pause()
		}
		return
	}
	if cn.wireState.PeerChoking() {
		cn.requestStallTimer.Reset(timeout)
		return
	}
	earliest, ok := cn.t.nextRequestExpiry(cn)
	if !ok {
		cn.requestStallTimer.Pause()
		return
	}
	delay := earliest.Add(timeout).Sub(time.Now())
	cn.requestStallTimer.Reset(max(time.Millisecond, delay))
}

func (cn *PeerConn) noteRequestProgress() {
	if cn.cl.config.RequestStallTimeout <= 0 || cn.wireState == nil {
		return
	}
	cn.setRequestSnubbedLocked(false)
	cn.armRequestStallTimerLocked()
}

func (cn *PeerConn) noteRequestWithoutProgress() {
	cn.armRequestStallTimerLocked()
}

func (cn *PeerConn) setRequestSnubbedLocked(snubbed bool) {
	if cn.requestSnubbed == snubbed {
		return
	}
	cn.requestSnubbed = snubbed
	if snubbed {
		torrent.Add("request snubs", 1)
	} else {
		torrent.Add("request unsnubs", 1)
	}
}
