package identity

import (
	"sync"
	"testing"
)

// When service, interface and bar start at the same time on a fresh folder, exactly one identity is created.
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
				id, err := LoadOrCreate(dir, "machine-a")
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
				t.Fatalf("round %d, process %d: %v", round, i, errs[i])
			}
			if fps[i] != fps[0] {
				t.Fatalf("round %d: two identities %s and %s", round, fps[0], fps[i])
			}
		}
	}
}
