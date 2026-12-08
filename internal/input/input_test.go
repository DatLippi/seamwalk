package input

import "testing"

func TestOpposite(t *testing.T) {
	for _, c := range []struct{ in, want Side }{{Left, Right}, {Right, Left}, {Top, Bottom}, {Bottom, Top}} {
		if got := c.in.Opposite(); got != c.want {
			t.Errorf("%v.Opposite() = %v, erwartet %v", c.in, got, c.want)
		}
	}
}

func TestFakeRecordsAndRefusesCross(t *testing.T) {
	f := NewFake()
	if err := f.Inject(Event{Kind: Move, DX: 3}); err != nil {
		t.Fatal(err)
	}
	if err := f.Inject(Event{Kind: Cross}); err == nil {
		t.Fatal("Cross lässt sich nicht einspielen, Fake nahm es an")
	}
	f.Push(Event{Kind: Cross, Side: Right, Frac: 0.25})
	if e := <-f.Events(); e.Side != Right || e.Frac != 0.25 {
		t.Fatalf("falsches Ereignis %+v", e)
	}
	inj, _, _ := f.Snapshot()
	if len(inj) != 1 || inj[0].DX != 3 {
		t.Fatalf("eingespielt: %+v", inj)
	}
	f.Close()
	f.Push(Event{Kind: Move}) // nach Close kein Absturz
	if _, ok := <-f.Events(); ok {
		t.Fatal("Kanal sollte geschlossen sein")
	}
}
