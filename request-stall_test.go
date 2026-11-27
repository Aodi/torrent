package torrent

import (
	"testing"
	"time"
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
			got := requestStallExpired(now, tc.progressAt, tc.timeout, tc.hasOutstanding)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRequestStallDoesNotCancelChokedRequests(t *testing.T) {
	now := time.Unix(100, 0)
	timeout := 5 * time.Second
	progressAt := now.Add(-timeout)
	if requestStallShouldCancel(now, progressAt, timeout, true, true) {
		t.Fatal("choked request was cancelled")
	}
	if !requestStallShouldCancel(now, progressAt, timeout, true, false) {
		t.Fatal("stalled unchoked request was not cancelled")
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
