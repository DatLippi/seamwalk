package portal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// tokenFile keeps whether the user agreed and one restore token per portal. A token is valid for one start, so take
// removes it from the file before it is used: neither a second try nor a restart after a crash uses it again.
type tokenFile struct {
	path string
	log  func(string, ...any)

	mu sync.Mutex // the worker reads while a session being opened takes and stores tokens
	m  map[string]string
}

func openTokens(path string, log func(string, ...any)) *tokenFile {
	t := &tokenFile{path: path, log: log, m: map[string]string{}}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &t.m)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log("stored permission not read, allow it once more: %v", err)
	}
	if t.m == nil { // the file said null
		t.m = map[string]string{}
	}
	return t
}

// agreedKey marks in the file that the user wants the desktop to be asked; it is no token.
const agreedKey = "agreed"

func (t *tokenFile) agreed() bool { t.mu.Lock(); defer t.mu.Unlock(); return t.m[agreedKey] != "" }

// agree stores that the user wants it, or no longer does.
func (t *tokenFile) agree(yes bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if yes == (t.m[agreedKey] != "") {
		return
	}
	if yes {
		t.m[agreedKey] = "yes"
	} else {
		delete(t.m, agreedKey)
	}
	t.save()
}

// has says whether there is a token for k.
func (t *tokenFile) has(k kind) bool { t.mu.Lock(); defer t.mu.Unlock(); return t.m[k.String()] != "" }

// Stored is what portal.json says while no service is asked.
type Stored struct {
	Agreed     bool // the user let the desktop ask
	Remembered bool // the desktop remembers both permissions
}

// ReadStored reads portal.json without changing it.
func ReadStored(path string) Stored {
	t := openTokens(path, func(string, ...any) {})
	return Stored{Agreed: t.agreed(), Remembered: t.has(remote) && t.has(capture)}
}

// take returns the token of k and forgets it; "" = none.
func (t *tokenFile) take(k kind) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	tok := t.m[k.String()]
	if tok != "" {
		delete(t.m, k.String())
		t.save()
	}
	return tok
}

// put stores the token for the next start.
func (t *tokenFile) put(k kind, tok string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.m[k.String()] = tok
	t.save()
}

// save writes the file; mu is held.
func (t *tokenFile) save() {
	if err := t.write(); err != nil {
		t.log("consent not stored, the desktop will ask again at the next start: %v", err)
	}
}

func (t *tokenFile) write() error {
	b, err := json.MarshalIndent(t.m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(t.path), ".portal-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), t.path)
	}
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("%s: %w", t.path, err)
	}
	return nil
}
