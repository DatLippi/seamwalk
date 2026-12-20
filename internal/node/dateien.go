// Dateien empfangen und senden. Ankommende Dateien werden unter einer Sperre gegen den freien Platz vorgemerkt;
// eine empfangene Datei bleibt nur liegen, wenn der Absender nach dem letzten Byte noch gekoppelt ist (stillPaired).
// Bis zum letzten Byte liegt sie unter einem Teilnamen (PartPrefix, 0600, mit flock gehalten) und bekommt erst dann
// ihren freien endgültigen Namen; Reste abgebrochener Läufe räumt RemoveStaleParts beim Start weg. Den Zielordner legt
// EnsureDownloadDir mit 0700 an.
// Die Meldung „Datei von …“ fasst noteFile je Nachbar zusammen (bremse.go).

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
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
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
	// Ein Name wie „-rf“ sähe in einer Befehlszeile wie eine Option aus. Bindestriche und Leerraum wechselnd bis zum
	// Fixpunkt abschneiden: aus „- --x“ wird sonst nach einem Durchgang „--x“.
	for trimmed := ""; trimmed != name; {
		trimmed = name
		name = strings.TrimLeft(strings.TrimSpace(name), "-")
	}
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

// PartPrefix beginnt den Namen einer Datei, die gerade ankommt; die Oberfläche zeigt sie nicht unter „Empfangen“.
// Solche Namen nimmt handleFile nicht von Nachbarn an, damit RemoveStaleParts nie eine fertige Datei für einen Rest hält.
const PartPrefix = ".seamwalk-teil-"

// EnsureDownloadDir legt den Zielordner für empfangene Dateien an und liefert ihn. Der Ordner selbst entsteht mit
// 0700, fehlende Elternordner wie ~/Downloads mit den üblichen Rechten (0755 abzüglich UMask). Der eigene
// Standardordner (~/Downloads/seamwalk) wird auf 0700 gesetzt, auch wenn ihn eine ältere Fassung offener angelegt
// hat; ein eingestellter Ordner (config.downloads) gehört dem Nutzer und behält seine Rechte.
func EnsureDownloadDir(cfg config.Config) (string, error) {
	dir := cfg.DownloadDir()
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if cfg.Downloads == "" {
		st, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if st.Mode().Perm() != 0o700 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return "", fmt.Errorf("Rechte von %s: %w", dir, err)
			}
		}
	}
	return dir, nil
}

// RemoveStaleParts löscht im Zielordner die Teildateien abgebrochener Übertragungen (Absturz, Stromausfall) und
// liefert ihre Zahl. Eine Teildatei, die ein laufender Empfang noch mit flock hält, bleibt liegen.
func RemoveStaleParts(dir string) int {
	paths, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*"))
	removed := 0
	for _, p := range paths {
		if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil && os.Remove(p) == nil {
			removed++
		}
		f.Close()
	}
	return removed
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
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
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
	if name == "" || strings.HasPrefix(name, PartPrefix) {
		return channel.Response{Err: fmt.Errorf("ungültiger Dateiname %q", r.Meta["name"])}
	}
	dir, err := EnsureDownloadDir(n.cfg)
	if err != nil {
		return channel.Response{Err: err}
	}
	in, err := n.reserveDisk(dir, r.From.Name, r.Length)
	if err != nil {
		return channel.Response{Err: err}
	}
	defer n.releaseDisk(in)
	f, err := os.CreateTemp(dir, PartPrefix+"*") // 0600
	if err != nil {
		return channel.Response{Err: err}
	}
	part := f.Name()
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // hält RemoveStaleParts eines anderen Dienstes fern; ohne flock geht es auch
	written, err := io.Copy(countingWriter{f, &in.written}, r.Body)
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
	var path string
	if err == nil {
		path, err = keepPart(dir, name, part)
	}
	if err != nil {
		os.Remove(part)
		return channel.Response{Err: err}
	}
	// Ergebnis muss im Zielordner liegen – sonst stimmt etwas mit SafeName nicht.
	if rel, err := filepath.Rel(dir, path); err != nil || escapesDir(rel) {
		os.Remove(path)
		return channel.Response{Err: errors.New("Pfad außerhalb des Zielordners")}
	}
	n.log.Printf("Datei von %s: %s (%s)", r.From.Name, path, map[bool]string{true: "1 Byte", false: fmt.Sprintf("%d Bytes", written)}[written == 1])
	n.noteFile(r.From.Name, filepath.Base(path)) // je Nachbar zusammengefasst, damit eine Flut kleiner Dateien nicht flutet
	return channel.Response{Meta: map[string]string{"pfad": path}}
}

// keepPart gibt einer fertigen Teildatei ihren endgültigen Namen: freePath belegt einen freien Namen exklusiv mit einer
// leeren Datei, das Umbenennen ersetzt genau diese. So überschreibt der Empfang nie eine fremde Datei, auch auf
// Dateisystemen ohne Hardlinks oder RENAME_NOREPLACE.
func keepPart(dir, name, part string) (string, error) {
	path, f, err := freePath(dir, name)
	if err != nil {
		return "", err
	}
	f.Close()
	if err := os.Rename(part, path); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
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

// MaxFile ist die größte Datei, die ein Nachbar schicken darf; dazu bleibt immer DiskReserve auf dem Ziel frei, auch
// wenn mehrere Dateien gleichzeitig ankommen. MaxFilesPerPeer ist die Zahl der Dateien, die ein Nachbar gleichzeitig
// schicken darf (seamwalk selbst schickt eine nach der anderen).
const (
	MaxFile         int64 = 16 << 30
	DiskReserve     int64 = 1 << 30
	MaxFilesPerPeer       = 4
)

// incomingFile ist eine laufende Übertragung hierher: angekündigte Länge und bisher geschriebene Bytes.
type incomingFile struct {
	from    string
	size    int64
	written atomic.Int64
}

// countingWriter zählt, was in die Datei geschrieben ist; der Rest der Übertragung bleibt vorgemerkt.
type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	k, err := c.w.Write(p)
	c.n.Add(int64(k))
	return k, err
}

// reserveDisk prüft eine ankommende Datei und merkt sie vor, in einem Schritt unter diskMu: Der freie Platz muss für
// sie und für den Rest aller laufenden Übertragungen reichen, und ein Nachbar schickt höchstens MaxFilesPerPeer
// Dateien gleichzeitig. releaseDisk gibt die Vormerkung frei.
func (n *Node) reserveDisk(dir, from string, size int64) (*incomingFile, error) {
	n.diskMu.Lock()
	defer n.diskMu.Unlock()
	open, pending := 0, int64(0)
	for in := range n.incoming {
		if in.from == from {
			open++
		}
		pending += in.size - in.written.Load()
	}
	if open >= MaxFilesPerPeer {
		return nil, fmt.Errorf("%s schickt schon %d Dateien gleichzeitig – erst eine fertig werden lassen", from, open)
	}
	if err := fitsOnDisk(dir, size, pending); err != nil {
		return nil, err
	}
	in := &incomingFile{from: from, size: size}
	n.incoming[in] = true
	return in, nil
}

func (n *Node) releaseDisk(in *incomingFile) {
	n.diskMu.Lock()
	defer n.diskMu.Unlock()
	delete(n.incoming, in)
}

// freeBytes liefert den freien Platz im Ordner (in Tests ersetzt).
var freeBytes = func(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// fitsOnDisk lehnt eine Datei ab, die über MaxFile liegt oder den Zielordner bis auf weniger als DiskReserve füllen würde.
// pending ist, was laufende Übertragungen noch schreiben werden.
func fitsOnDisk(dir string, size, pending int64) error {
	if size < 0 || size > MaxFile {
		return fmt.Errorf("Datei zu groß: %d Bytes (höchstens %d GiB)", size, MaxFile>>30)
	}
	free, err := freeBytes(dir)
	if err != nil {
		return fmt.Errorf("freier Platz in %s: %w", dir, err)
	}
	if size > free-DiskReserve-pending {
		if pending > 0 {
			return fmt.Errorf("zu wenig Platz in %s: %d MiB frei, davon %d MiB für laufende Übertragungen vorgemerkt, Datei %d MiB, 1 GiB bleibt frei", dir, free>>20, pending>>20, size>>20)
		}
		return fmt.Errorf("zu wenig Platz in %s: %d MiB frei, Datei %d MiB, 1 GiB bleibt frei", dir, free>>20, size>>20)
	}
	return nil
}
