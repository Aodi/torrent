package torrent

import (
	"testing"
	"time"
)

func TestReleasedTimerPauseAndPermanentStop(t *testing.T) {
	fired := make(chan struct{}, 1)
	timer := newReleasedTimer(time.Hour, func() { fired <- struct{}{} })
	defer timer.Stop()
	timer.Pause()
	if timer.f.Load() == nil {
		t.Fatal("Pause released the callback")
	}
	timer.Reset(time.Millisecond)
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("Reset after Pause did not fire")
	}
	timer.Stop()
	if timer.f.Load() != nil {
		t.Fatal("Stop retained the callback")
	}
	timer.Reset(time.Millisecond)
	if timer.f.Load() != nil {
		t.Fatal("Reset revived a permanently stopped timer")
	}
}
