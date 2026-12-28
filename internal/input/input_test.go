package input

import "testing"

func TestOpposite(t *testing.T) {
	for _, c := range []struct{ in, want Side }{{Left, Right}, {Right, Left}, {Top, Bottom}, {Bottom, Top}} {
		if got := c.in.Opposite(); got != c.want {
			t.Errorf("%v.Opposite() = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestFakeRecordsAndRefusesCross(t *testing.T) {
	f := NewFake()
	if err := f.Inject(Event{Kind: Move, DX: 3}); err != nil {
		t.Fatal(err)
	}
	if err := f.Inject(Event{Kind: Cross}); err == nil {
		t.Fatal("Cross cannot be injected, but the fake took it")
	}
	f.Push(Event{Kind: Cross, Side: Right, Frac: 0.25})
	if e := <-f.Events(); e.Side != Right || e.Frac != 0.25 {
		t.Fatalf("wrong event %+v", e)
	}
	inj, _, _ := f.Snapshot()
	if len(inj) != 1 || inj[0].DX != 3 {
		t.Fatalf("injected: %+v", inj)
	}
	f.Close()
	f.Push(Event{Kind: Move}) // no crash after Close
	if _, ok := <-f.Events(); ok {
		t.Fatal("channel should be closed")
	}
}
