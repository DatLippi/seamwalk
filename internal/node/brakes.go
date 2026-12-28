// Brakes against floods: rate limits per neighbor (lock, changes from the ping), combined notifications
// "file from …" and throttled log lines for refused handshakes.

package node

import (
	"fmt"
	"net"
	"sync"
	"time"
)

// Limits of the brakes. LockEvery: at most this often the service takes a "lock" per neighbor. PingLearnEvery: at
// most this often it stores changes from a neighbor's ping (address, port, seat); a service pings every 15 s, so a
// throttled change comes with the next ping. FileNoteEvery: for this long it combines further notifications "file
// from …" of a neighbor into one. RejectLogEvery: at most this often it writes a line "refused" per sender;
// it remembers rejectLogHosts senders, all others count together.
const (
	LockEvery      = 3 * time.Second
	PingLearnEvery = 10 * time.Second
	FileNoteEvery  = 5 * time.Second
	RejectLogEvery = time.Minute
	rejectLogHosts = 256
)

// otherHosts is the shared key of the throttle when it cannot remember another sender.
const otherHosts = "other senders"

// brakes holds the state of all brakes of a node. The keys of last and files are names of paired machines (limited
// by the trust list); rejects is limited to rejectLogHosts entries.
type brakes struct {
	mu        sync.Mutex
	now       func() time.Time
	fileEvery time.Duration
	last      map[string]time.Time  // kind and neighbor → last accepted request
	files     map[string]int        // neighbor → files since the last notification, while its window is open
	rejects   map[string]*rejectLog // sender → last line and attempts throttled since
	windows   map[string]*burstWin  // kind and neighbor → window for allowN
}

type rejectLog struct {
	at      time.Time
	skipped int
}

func newBrakes() *brakes {
	return &brakes{now: time.Now, fileEvery: FileNoteEvery, last: map[string]time.Time{}, files: map[string]int{}, rejects: map[string]*rejectLog{}}
}

// allow says whether neighbor peer may make a request of kind kind again (the last accepted one is at least every
// ago), and then notes it.
func (b *brakes) allow(kind, peer string, every time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := kind + "\x00" + peer
	now := b.now()
	if at, ok := b.last[key]; ok && now.Sub(at) < every {
		return false
	}
	b.last[key] = now
	return true
}

// allowN says whether neighbor peer may make a request of kind kind: at most burst in a window of window (the window
// starts with the first request after it). The keys are names of paired machines.
func (b *brakes) allowN(kind, peer string, burst int, window time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.windows == nil {
		b.windows = map[string]*burstWin{}
	}
	key := kind + "\x00" + peer
	now := b.now()
	w := b.windows[key]
	if w == nil || now.Sub(w.start) >= window {
		w = &burstWin{start: now}
		b.windows[key] = w
	}
	if w.count >= burst {
		return false
	}
	w.count++
	return true
}

type burstWin struct {
	start time.Time
	count int
}

// rejected says whether a refused handshake from remote belongs in the log as a line, and how many attempts of the
// same sender were throttled since the last line (other: they count under otherHosts).
func (b *brakes) rejected(remote string) (write bool, skipped int, other bool) {
	key := rejectKey(remote)
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if _, ok := b.rejects[key]; !ok && len(b.rejects) >= rejectLogHosts {
		b.pruneRejects(now)
		if len(b.rejects) >= rejectLogHosts {
			key = otherHosts
		}
	}
	e := b.rejects[key]
	if e == nil {
		e = &rejectLog{}
		b.rejects[key] = e
	} else if now.Sub(e.at) < RejectLogEvery {
		e.skipped++
		return false, 0, key == otherHosts
	}
	skipped, e.at, e.skipped = e.skipped, now, 0
	return true, skipped, key == otherHosts
}

// pruneRejects forgets senders whose last line is older than RejectLogEvery. Throttled attempts that were not
// reported yet move to otherHosts and come with its next line.
func (b *brakes) pruneRejects(now time.Time) {
	lost := 0
	for k, e := range b.rejects {
		if k != otherHosts && now.Sub(e.at) >= RejectLogEvery {
			lost += e.skipped
			delete(b.rejects, k)
		}
	}
	if lost > 0 {
		if b.rejects[otherHosts] == nil {
			b.rejects[otherHosts] = &rejectLog{at: now}
		}
		b.rejects[otherHosts].skipped += lost
	}
}

// rejectKey is the key of a sender: its IP without port, IPv6 per /64 (like the places before the header in the channel).
func rejectKey(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// logRejected writes a refused handshake to the log, throttled (Server.Rejected): per sender at most one line per
// RejectLogEvery, with the number of attempts throttled since.
func (n *Node) logRejected(remote string, err error) {
	write, skipped, other := n.brakes.rejected(remote)
	if !write {
		return
	}
	switch {
	case skipped > 0 && other:
		n.log.Printf("refused: %s – %v (%d more from other senders since the last line)", remote, err, skipped)
	case skipped > 0:
		n.log.Printf("refused: %s – %v (%d more from there since the last line)", remote, err, skipped)
	default:
		n.log.Printf("refused: %s – %v", remote, err)
	}
}

// noteFile reports an arrived file on the desktop. A neighbor's first one comes at once; further ones that follow
// within FileNoteEvery are combined into one notification at the end of the window (flushFileNotes).
func (n *Node) noteFile(from, name string) {
	if n.desk == nil {
		return
	}
	b := n.brakes
	b.mu.Lock()
	if _, open := b.files[from]; open {
		b.files[from]++
		b.mu.Unlock()
		return
	}
	b.files[from] = 0
	every := b.fileEvery
	b.mu.Unlock()
	n.desk.Notify("File from "+from, name)
	time.AfterFunc(every, func() { n.flushFileNotes(from) })
}

// flushFileNotes closes a neighbor's window and reports how many files still came in it.
func (n *Node) flushFileNotes(from string) {
	b := n.brakes
	b.mu.Lock()
	more := b.files[from]
	delete(b.files, from)
	b.mu.Unlock()
	if n.desk == nil {
		return
	}
	switch {
	case more == 1:
		n.desk.Notify("File from "+from, "1 more file")
	case more > 1:
		n.desk.Notify("Files from "+from, fmt.Sprintf("%d more files", more))
	}
}
