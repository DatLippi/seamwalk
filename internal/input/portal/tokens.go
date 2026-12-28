package portal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// tokenFile keeps one restore token per portal. A token is valid for one start, so take removes it from the file
// before it is used: neither a second try nor a restart after a crash uses it again.
type tokenFile struct {
	path string
	log  func(string, ...any)
	m    map[string]string
}

func openTokens(path string, log func(string, ...any)) *tokenFile {
	t := &tokenFile{path: path, log: log, m: map[string]string{}}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &t.m)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log("stored consent not read, the desktop will ask again: %v", err)
	}
	if t.m == nil { // the file said null
		t.m = map[string]string{}
	}
	return t
}

// take returns the token of k and forgets it; "" = none.
func (t *tokenFile) take(k kind) string {
	tok := t.m[k.String()]
	if tok != "" {
		delete(t.m, k.String())
		t.save()
	}
	return tok
}

// put stores the token for the next start.
func (t *tokenFile) put(k kind, tok string) {
	t.m[k.String()] = tok
	t.save()
}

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
