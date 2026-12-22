package wl

import "testing"

type panicky struct{ calls int }

func (p *panicky) Dispatch(uint32, int, []byte) {
	p.calls++
	var s any
	_ = s.(*struct{}) // as go-wayland does for an event for an object already destroyed
}

// An event for a destroyed object must not end the loop: it is dropped and counted.
func TestDispatchSurvivesEventForDestroyedObject(t *testing.T) {
	var s Session
	p := &panicky{}
	s.dispatch(p, 0, -1, nil)
	s.dispatch(p, 0, -1, nil)
	if p.calls != 2 || s.Discarded.Load() != 2 {
		t.Fatalf("calls %d, dropped %d", p.calls, s.Discarded.Load())
	}
}
