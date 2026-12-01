package torrent

import (
	"testing"
	"time"

	peerWire "github.com/anacrolix/torrent/internal/peer-wire"
)

func TestRequestStallExpired(t *testing.T) {
	now := time.Unix(100, 0)
	timeout := 20 * time.Second
	for _, tc := range []struct {
		name           string
		progressAt     time.Time
		timeout        time.Duration
		hasOutstanding bool
		want           bool
	}{
		{name: "disabled", progressAt: now.Add(-time.Minute), hasOutstanding: true},
		{name: "no requests", progressAt: now.Add(-time.Minute), timeout: timeout},
		{name: "not started", timeout: timeout, hasOutstanding: true},
		{name: "before deadline", progressAt: now.Add(-timeout + time.Nanosecond), timeout: timeout, hasOutstanding: true},
		{name: "at deadline", progressAt: now.Add(-timeout), timeout: timeout, hasOutstanding: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.hasOutstanding {
				return
			}
			got := requestDeadlineExpired(now, tc.progressAt, tc.timeout)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRequestStallDoesNotCancelChokedRequests(t *testing.T) {
	now := time.Unix(100, 0)
	timeout := 5 * time.Second
	peer := &PeerConn{wireState: new(peerWire.State)}
	req := RequestIndex(1)
	peer.requestIndexes().Requests.Add(req)
	tor := &Torrent{requestState: map[RequestIndex]requestState{
		req: {when: now.Add(-timeout), holders: map[*PeerConn]time.Time{peer: now.Add(-timeout)}},
	}}
	peer.wireState.RecvChoke()
	if got := tor.expiredRequestIndexes(peer, now, timeout); len(got) != 0 {
		t.Fatalf("choked requests expired: %v", got)
	}
	peer.wireState.RecvUnchoke()
	if got := tor.expiredRequestIndexes(peer, now, timeout); len(got) != 1 {
		t.Fatalf("unchoked stale requests did not expire: %v", got)
	}
}

func TestRequestUpdateDue(t *testing.T) {
	now := time.Unix(100, 0)
	interval := 3 * time.Second
	for _, tc := range []struct {
		last time.Time
		want bool
	}{
		{last: time.Time{}, want: true},
		{last: now.Add(-interval + time.Nanosecond)},
		{last: now.Add(-interval), want: true},
	} {
		if got := requestUpdateDue(now, tc.last, interval); got != tc.want {
			t.Fatalf("last=%v: got %v, want %v", tc.last, got, tc.want)
		}
	}
}
