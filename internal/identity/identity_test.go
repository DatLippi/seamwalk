package identity

import (
	"sync"
	"testing"
)

// Starten Dienst, Oberfläche und Leiste gleichzeitig auf einem frischen Ordner, entsteht genau eine Identität.
func TestConcurrentLoadOrCreateMakesOneIdentity(t *testing.T) {
	for round := 0; round < 10; round++ {
		dir := t.TempDir()
		const n = 8
		fps := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				id, err := LoadOrCreate(dir, "rechner-a")
				errs[i] = err
				if err == nil {
					fps[i] = id.Fingerprint
				}
			}(i)
		}
		close(start)
		wg.Wait()
		for i := 0; i < n; i++ {
			if errs[i] != nil {
				t.Fatalf("Runde %d, Prozess %d: %v", round, i, errs[i])
			}
			if fps[i] != fps[0] {
				t.Fatalf("Runde %d: zwei Identitäten %s und %s", round, fps[0], fps[i])
			}
		}
	}
}
