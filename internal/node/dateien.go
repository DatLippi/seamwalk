// Dateien empfangen und senden. Eine empfangene Datei bleibt nur liegen, wenn der Absender nach dem letzten Byte
// noch gekoppelt ist (stillPaired).

package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// ---- Dateien ----

// SafeName macht aus einem übertragenen Dateinamen einen Namen ohne Pfad. Leer heißt: nicht annehmbar.
func SafeName(name string) string {
	// „\“ gilt als Trenner, auch wenn es unter Linux ein gewöhnliches Zeichen ist: lieber ein gekürzter Name als ein
	// Ausbruch aus dem Zielordner, falls der Absender einen anderen Pfadstil schickt (Eigenschaft „Pfad-Ausbruch“).
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f || r == '/' || ui.Clean(string(r)) == "" {
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), "-") // ein Name wie „-rf“ sähe in einer Befehlszeile wie eine Option aus
	name = strings.TrimSpace(name)
	if strings.Trim(name, ".") == "" { // leer, „.“, „..“ und jede reine Punktfolge
		return ""
	}
	if len(name) > 200 {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		cut := 200 - len(ext)
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut-- // nicht mitten in einem Zeichen schneiden
		}
		name = name[:cut] + ext
	}
	return name
}

// freePath liefert dir/name oder dir/name (2), (3) … , je nachdem, was frei ist.
func freePath(dir, name string) (string, *os.File, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if strings.Trim(stem, ".") == "" {
		stem, ext = name, "" // "..txt": die Endung gehört zum Namen, sonst entsteht ". (2).txt"
	}
	for i := 1; i < 1000; i++ {
		cand := name
		if i > 1 {
			cand = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		p := filepath.Join(dir, cand)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return p, f, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	return "", nil, errors.New("kein freier Dateiname")
}

func (n *Node) handleFile(ctx context.Context, r *channel.Request) channel.Response {
	name := SafeName(r.Meta["name"])
	if name == "" {
		return channel.Response{Err: fmt.Errorf("ungültiger Dateiname %q", r.Meta["name"])}
	}
	dir := n.cfg.DownloadDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return channel.Response{Err: err}
	}
	if err := fitsOnDisk(dir, r.Length); err != nil {
		return channel.Response{Err: err}
	}
	path, f, err := freePath(dir, name)
	if err != nil {
		return channel.Response{Err: err}
	}
	written, err := io.Copy(f, r.Body)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && written != r.Length {
		err = fmt.Errorf("unvollständig: %d von %d Bytes", written, r.Length)
	}
	if err == nil && !n.stillPaired(r) { // entkoppelt, während die Datei kam: nichts ablegen, nichts melden
		err = errNotPaired
	}
	if err != nil {
		os.Remove(path)
		return channel.Response{Err: err}
	}
	// Ergebnis muss im Zielordner liegen – sonst stimmt etwas mit SafeName nicht.
	if rel, err := filepath.Rel(dir, path); err != nil || escapesDir(rel) {
		os.Remove(path)
		return channel.Response{Err: errors.New("Pfad außerhalb des Zielordners")}
	}
	n.log.Printf("Datei von %s: %s (%s)", r.From.Name, path, map[bool]string{true: "1 Byte", false: fmt.Sprintf("%d Bytes", written)}[written == 1])
	if n.desk != nil {
		n.desk.Notify("Datei von "+r.From.Name, filepath.Base(path))
	}
	return channel.Response{Meta: map[string]string{"pfad": path}}
}

// escapesDir sagt, ob ein relativer Pfad aus seinem Ordner hinausführt. Eine Datei namens "..txt" tut das nicht.
func escapesDir(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SendResult ist das Ergebnis einer übertragenen Datei.
type SendResult struct {
	File   string        `json:"datei"`
	To     string        `json:"an"`
	Remote string        `json:"pfad"`
	Bytes  int64         `json:"bytes"`
	Took   time.Duration `json:"dauer_ns"`
}

// Target liefert den Nachbarn für „schick es dorthin, wo die Maus ist“.
func (n *Node) Target(to string) (trust.Peer, error) {
	if to != "" {
		p, ok := n.store.Get(to)
		if !ok {
			return trust.Peer{}, fmt.Errorf("%q ist nicht gekoppelt – `seamwalk nachbarn` zeigt die gekoppelten", to)
		}
		return p, nil
	}
	n.mu.Lock()
	active, last := n.active, n.lastVisited
	n.mu.Unlock()
	if active != n.cfg.Name {
		if p, ok := n.store.Get(active); ok && !n.looksOff(p.Name) {
			return p, nil
		}
	}
	peers := n.store.List()
	if len(peers) == 1 {
		return peers[0], nil
	}
	// Die Maus ist hier: Dateien gehen dorthin, wo sie zuletzt war – solange dieser Rechner antwortet.
	if p, ok := n.store.Get(last); ok && !n.looksOff(p.Name) {
		return p, nil
	}
	if len(peers) == 0 {
		return trust.Peer{}, errors.New("noch kein Rechner gekoppelt – `seamwalk koppeln`")
	}
	var up []trust.Peer
	for _, p := range peers {
		if !n.looksOff(p.Name) {
			up = append(up, p)
		}
	}
	if len(up) == 1 {
		return up[0], nil
	}
	if len(up) == 0 {
		var names []string
		for _, p := range peers {
			names = append(names, p.Name)
		}
		sort.Strings(names)
		return trust.Peer{}, fmt.Errorf("kein Nachbar erreichbar (%s aus)", strings.Join(names, ", "))
	}
	if p, ok := n.store.Get(last); ok {
		return trust.Peer{}, fmt.Errorf("%s ist aus – mit --an NAME sagen, wohin", p.Name)
	}
	return trust.Peer{}, errors.New("die Maus ist auf diesem Rechner – mit --an NAME sagen, wohin")
}

// SendFile schickt eine Datei an to ("" = aktiver Rechner).
func (n *Node) SendFile(ctx context.Context, path, to string) (SendResult, error) {
	p, err := n.Target(to)
	if err != nil {
		return SendResult{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return SendResult{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return SendResult{}, err
	}
	if st.IsDir() {
		return SendResult{}, fmt.Errorf("%s ist ein Ordner – Ordner werden nicht geschickt", path)
	}
	start := time.Now()
	hdr, _, err := n.client.Call(ctx, p, "datei", map[string]string{"name": filepath.Base(path)}, f, st.Size(), 1<<10)
	if err != nil {
		n.setReachable(p.Name, err)
		return SendResult{}, err
	}
	return SendResult{File: path, To: p.Name, Remote: hdr.Meta["pfad"], Bytes: st.Size(), Took: time.Since(start)}, nil
}

// MaxFile ist die größte Datei, die ein Nachbar schicken darf; dazu bleibt immer DiskReserve auf dem Ziel frei.
const (
	MaxFile     int64 = 16 << 30
	DiskReserve int64 = 1 << 30
)

// freeBytes liefert den freien Platz im Ordner (in Tests ersetzt).
var freeBytes = func(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// fitsOnDisk lehnt eine Datei ab, die über MaxFile liegt oder den Zielordner bis auf weniger als DiskReserve füllen würde.
func fitsOnDisk(dir string, size int64) error {
	if size < 0 || size > MaxFile {
		return fmt.Errorf("Datei zu groß: %d Bytes (höchstens %d GiB)", size, MaxFile>>30)
	}
	free, err := freeBytes(dir)
	if err != nil {
		return fmt.Errorf("freier Platz in %s: %w", dir, err)
	}
	if size > free-DiskReserve {
		return fmt.Errorf("zu wenig Platz in %s: %d MiB frei, Datei %d MiB, 1 GiB bleibt frei", dir, free>>20, size>>20)
	}
	return nil
}
