package demo

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/lippistudio/seamwalk/internal/ui"
)

// Der ganze Weg zwischen zwei Knoten, mit Fake-Desktop und Fake-Eingabe.
func TestEndToEnd(t *testing.T) {
	ui.Color = false
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out bytes.Buffer
	rep, _, err := Run(ctx, t.TempDir(), &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if rep.Failed() != 0 || len(rep.Steps) != 11 {
		t.Fatalf("%d von %d fehlgeschlagen:\n%s", rep.Failed(), len(rep.Steps), out.String())
	}
	if rep.Total > 5*time.Second {
		t.Fatalf("zu langsam: %v", rep.Total)
	}
	t.Log("\n" + out.String())
}
