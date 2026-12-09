package wl

import "testing"

type panicky struct{ calls int }

func (p *panicky) Dispatch(uint32, int, []byte) {
	p.calls++
	var s any
	_ = s.(*struct{}) // wie go-wayland bei einem Ereignis für ein schon zerstörtes Objekt
}

// Ein Ereignis für ein zerstörtes Objekt darf die Schleife nicht beenden: Es wird verworfen und gezählt.
func TestDispatchSurvivesEventForDestroyedObject(t *testing.T) {
	var s Session
	p := &panicky{}
	s.dispatch(p, 0, -1, nil)
	s.dispatch(p, 0, -1, nil)
	if p.calls != 2 || s.Discarded.Load() != 2 {
		t.Fatalf("Aufrufe %d, verworfen %d", p.calls, s.Discarded.Load())
	}
}
