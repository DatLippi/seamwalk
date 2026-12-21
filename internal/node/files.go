// Receiving and sending files. Incoming files are reserved against the free space under a lock; a received file
// stays only if the sender is still paired after the last byte (stillPaired). Until the last byte it sits under a
// part name (PartPrefix, 0600, held with flock) and only then gets its free final name; RemoveStaleParts clears
// leftovers of aborted runs at start. EnsureDownloadDir creates the target folder with 0700.
// The notification „file from …“ is combined per neighbor by noteFile (brakes.go).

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

// ---- Files ----

// SafeName turns a transferred file name into a name without a path. Empty means: not acceptable.
func SafeName(name string) string {
	// „\“ counts as a separator, even though it is an ordinary character on Linux: better a shortened name than an
	// escape from the target folder if the sender sends another path style (property „path-escape“).
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f || r == '/' || ui.Clean(string(r)) == "" {
			return -1
		}
		return r
	}, name)
	// A name like „-rf“ would look like an option on a command line. Trim dashes and whitespace alternately up to the
	// fixed point: otherwise „- --x“ becomes „--x“ after one pass.
	for trimmed := ""; trimmed != name; {
		trimmed = name
		name = strings.TrimLeft(strings.TrimSpace(name), "-")
	}
	if strings.Trim(name, ".") == "" { // empty, „.“, „..“ and any pure run of dots
		return ""
	}
	if len(name) > 200 {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		cut := 200 - len(ext)
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut-- // do not cut in the middle of a character
		}
		name = name[:cut] + ext
	}
	return name
}

// PartPrefix starts the name of a file that is arriving right now; the interface does not show it under „Received“.
// handleFile does not take such names from neighbors, so that RemoveStaleParts never takes a finished file for a leftover.
const PartPrefix = ".seamwalk-part-"

// EnsureDownloadDir creates the target folder for received files and returns it. The folder itself is created with
// 0700, missing parent folders like ~/Downloads with the usual permissions (0755 minus UMask). The own default folder
// (~/Downloads/seamwalk) is set to 0700, even if an older version created it more open; a configured folder
// (config.downloads) belongs to the user and keeps its permissions.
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
				return "", fmt.Errorf("permissions of %s: %w", dir, err)
			}
		}
	}
	return dir, nil
}

// RemoveStaleParts deletes the part files of aborted transfers in the target folder (crash, power cut) and returns
// their number. A part file that a running receipt still holds with flock stays.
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

// freePath returns dir/name or dir/name (2), (3) …, whichever is free.
func freePath(dir, name string) (string, *os.File, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if strings.Trim(stem, ".") == "" {
		stem, ext = name, "" // "..txt": the extension belongs to the name, otherwise ". (2).txt" comes out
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
	return "", nil, errors.New("no free file name")
}

func (n *Node) handleFile(ctx context.Context, r *channel.Request) channel.Response {
	name := SafeName(r.Meta["name"])
	if name == "" || strings.HasPrefix(name, PartPrefix) {
		return channel.Response{Err: fmt.Errorf("invalid file name %q", r.Meta["name"])}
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
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // keeps RemoveStaleParts of another service away; it works without flock too
	written, err := io.Copy(countingWriter{f, &in.written}, r.Body)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && written != r.Length {
		err = fmt.Errorf("incomplete: %d of %d bytes", written, r.Length)
	}
	if err == nil && !n.stillPaired(r) { // unpaired while the file arrived: keep nothing, report nothing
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
	// The result must be in the target folder – otherwise something is wrong with SafeName.
	if rel, err := filepath.Rel(dir, path); err != nil || escapesDir(rel) {
		os.Remove(path)
		return channel.Response{Err: errors.New("path outside the target folder")}
	}
	n.log.Printf("file from %s: %s (%s)", r.From.Name, path, map[bool]string{true: "1 byte", false: fmt.Sprintf("%d bytes", written)}[written == 1])
	n.noteFile(r.From.Name, filepath.Base(path)) // combined per neighbor, so that a flood of small files does not flood
	return channel.Response{Meta: map[string]string{"path": path}}
}

// keepPart gives a finished part file its final name: freePath claims a free name exclusively with an empty file, the
// rename replaces exactly that one. So a receipt never overwrites a foreign file, also on filesystems without hard
// links or RENAME_NOREPLACE.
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

// escapesDir says whether a relative path leads out of its folder. A file named "..txt" does not.
func escapesDir(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SendResult is the result of a transferred file.
type SendResult struct {
	File   string        `json:"file"`
	To     string        `json:"to"`
	Remote string        `json:"path"`
	Bytes  int64         `json:"bytes"`
	Took   time.Duration `json:"took_ns"`
}

// Target returns the neighbor for „send it where the mouse is“.
func (n *Node) Target(to string) (trust.Peer, error) {
	if to != "" {
		p, ok := n.store.Get(to)
		if !ok {
			return trust.Peer{}, fmt.Errorf("%q is not paired – `seamwalk neighbors` shows the paired ones", to)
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
	// The mouse is here: files go where it was last – as long as that machine answers.
	if p, ok := n.store.Get(last); ok && !n.looksOff(p.Name) {
		return p, nil
	}
	if len(peers) == 0 {
		return trust.Peer{}, errors.New("no machine paired yet – `seamwalk pair`")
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
		return trust.Peer{}, fmt.Errorf("no neighbor reachable (%s off)", strings.Join(names, ", "))
	}
	if p, ok := n.store.Get(last); ok {
		return trust.Peer{}, fmt.Errorf("%s is off – say where with --to NAME", p.Name)
	}
	return trust.Peer{}, errors.New("the mouse is on this machine – say where with --to NAME")
}

// SendFile sends a file to to ("" = active machine).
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
		return SendResult{}, fmt.Errorf("%s is a folder – folders are not sent", path)
	}
	start := time.Now()
	hdr, _, err := n.client.Call(ctx, p, "file", map[string]string{"name": filepath.Base(path)}, f, st.Size(), 1<<10)
	if err != nil {
		n.setReachable(p.Name, err)
		return SendResult{}, err
	}
	return SendResult{File: path, To: p.Name, Remote: hdr.Meta["path"], Bytes: st.Size(), Took: time.Since(start)}, nil
}

// MaxFile is the largest file a neighbor may send; DiskReserve always stays free on the target on top of it, also
// when several files arrive at once. MaxFilesPerPeer is the number of files a neighbor may send at once (seamwalk
// itself sends one after the other).
const (
	MaxFile         int64 = 16 << 30
	DiskReserve     int64 = 1 << 30
	MaxFilesPerPeer       = 4
)

// incomingFile is a running transfer to here: announced length and bytes written so far.
type incomingFile struct {
	from    string
	size    int64
	written atomic.Int64
}

// countingWriter counts what is written to the file; the rest of the transfer stays reserved.
type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	k, err := c.w.Write(p)
	c.n.Add(int64(k))
	return k, err
}

// reserveDisk checks an incoming file and reserves it, in one step under diskMu: the free space must suffice for it
// and for the rest of all running transfers, and a neighbor sends at most MaxFilesPerPeer files at once. releaseDisk
// frees the reservation.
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
		return nil, fmt.Errorf("%s is already sending %d files at once – let one finish first", from, open)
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

// freeBytes returns the free space in the folder (replaced in tests).
var freeBytes = func(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// fitsOnDisk refuses a file that is above MaxFile or would fill the target folder to less than DiskReserve.
// pending is what running transfers will still write.
func fitsOnDisk(dir string, size, pending int64) error {
	if size < 0 || size > MaxFile {
		return fmt.Errorf("file too large: %d bytes (at most %d GiB)", size, MaxFile>>30)
	}
	free, err := freeBytes(dir)
	if err != nil {
		return fmt.Errorf("free space in %s: %w", dir, err)
	}
	if size > free-DiskReserve-pending {
		if pending > 0 {
			return fmt.Errorf("too little space in %s: %d MiB free, %d MiB of it reserved for running transfers, file %d MiB, 1 GiB stays free", dir, free>>20, pending>>20, size>>20)
		}
		return fmt.Errorf("too little space in %s: %d MiB free, file %d MiB, 1 GiB stays free", dir, free>>20, size>>20)
	}
	return nil
}
