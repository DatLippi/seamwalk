// Package gui is the graphical interface of seamwalk: a small web server that listens only on this machine
// (127.0.0.1) and serves the page from the binary. It knows neither the service nor the trust list itself but talks
// through the interface Backend, which cmd/seamwalk implements. So everything can be tested against a fake.
//
// Guard: a window opens with a one-time ticket (?t=…, valid for two minutes). The server trades it for a session key
// that the page keeps only in its own session storage and sends with every request in the header
// X-Seamwalk-Session. There is no cookie: browsers send cookies to every port of the same address, so also to foreign
// programs on 127.0.0.1. Only the command `seamwalk gui` knows the permanent key (gui.json, 0600); it uses it to get
// new tickets (POST /api/ticket). The key itself never goes over the wire: the command sends a fresh nonce and a
// proof HMAC(key, nonce), the server answers with a ticket and its own proof over the same nonce (other label). A
// foreign program that took the old port after a crash so gets nothing usable and cannot pose as the interface. The
// Host header must be the own address (against DNS rebinding); changing requests need the header X-Seamwalk and, if
// present, a matching Origin (against foreign web pages in the same browser). Every answer carries
// Cross-Origin-Resource-Policy same-origin, so foreign pages cannot embed the interface and so detect it; the server
// closes idle connections after idleTimeout.
package gui

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/mesh"
)

//go:embed web
var webFS embed.FS

// Icon is the program icon (SVG), the same as in the window and in the app launcher.
func Icon() []byte {
	b, _ := webFS.ReadFile("web/icon.svg")
	return b
}

// Headers of the access.
const (
	SessionHeader = "X-Seamwalk-Session" // session key of the page
	NonceHeader   = "X-Seamwalk-Nonce"   // fresh nonce from `seamwalk gui`, only for POST /api/ticket
	ProofHeader   = "X-Seamwalk-Proof"   // TicketProof over the nonce, only for POST /api/ticket
)

// Labels of the two proofs: a proof of the command so never counts as a proof of the server and the other way round.
const (
	ticketLabel = "seamwalk-gui-ticket\x00"
	serverLabel = "seamwalk-gui-server\x00"
	nonceBytes  = 32
)

func proof(label, token, nonce string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte(label + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// TicketProof is the proof with which `seamwalk gui` gets a ticket: HMAC-SHA256 with the permanent key over the nonce.
func TicketProof(token, nonce string) string { return proof(ticketLabel, token, nonce) }

// ServerProof is the server's proof in the answer to POST /api/ticket: it knows the permanent key.
func ServerProof(token, nonce string) string { return proof(serverLabel, token, nonce) }

// NewNonce returns a fresh nonce for POST /api/ticket.
func NewNonce() (string, error) {
	b := make([]byte, nonceBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func validNonce(n string) bool {
	b, err := hex.DecodeString(n)
	return err == nil && len(b) == nonceBytes
}

// Limits of the access.
const (
	ticketTTL   = 2 * time.Minute
	maxTickets  = 16
	maxSessions = 16
)

// Neighbor is a paired machine on the map.
type Neighbor struct {
	Name   string `json:"name"`
	Side   string `json:"side"`
	Online bool   `json:"online"`
	Seat   bool   `json:"seat,omitempty"`
	Addr   string `json:"address,omitempty"`
	Port   int    `json:"port,omitempty"`
	Edge   string `json:"edge,omitempty"`   // own mode of the transition there; empty = like all
	Open   bool   `json:"open"`             // the transition is open right now (only while the service runs)
	There  string `json:"there,omitempty"`  // across a corner: the edge of the other machine this machine is at; empty = opposite
	Drift  string `json:"drift,omitempty"`  // it sees the layout differently (text from seamwalk neighbors)
	Why    string `json:"reason,omitempty"` // why it is unreachable (from the service)
	Away   bool   `json:"away,omitempty"`   // not adjacent on the map: transition closed, pairing stays
	// NoMouse says why it takes no mouse right now although it is online (its own words).
	NoMouse string `json:"input_reason,omitempty"`
}

// State is what the page needs to know about "now".
type State struct {
	Running   bool       `json:"service"`   // the seamwalk service runs
	Unit      string     `json:"unit"`      // systemd state of the service: active, inactive, unknown
	Name      string     `json:"machine"`   // this machine
	Seat      bool       `json:"seat"`      // seat machine
	Desktop   string     `json:"desktop"`   // detected desktop
	Net       string     `json:"network"`   // lan or tailscale
	Edge      string     `json:"edge"`      // seamless, hold, toggle
	EdgeOpen  bool       `json:"edge_open"` // open right now
	Active    string     `json:"active"`    // who has the mouse
	Mic       string     `json:"mic"`       // mic mode
	Dictation string     `json:"dictation"` // ready, recording, …
	Neighbors []Neighbor `json:"neighbors"` //
	ClipSent  int        `json:"clipboard_sent"`
	ClipRecv  int        `json:"clipboard_received"`
	Version   string     `json:"version"`
	Brake     string     `json:"brake"`                   // text about the emergency brake
	BrakeOn   bool       `json:"brake_on"`                // is an emergency brake set
	NoMouse   string     `json:"input_reason,omitempty"`  // why the mouse cannot cross here right now (from the service)
	Consent   string     `json:"consent,omitempty"`       // the desktop wants a yes from the user: needed or asking
	Steps     []string   `json:"consent_steps,omitempty"` // what its dialogs ask and what to click
	Problem   string     `json:"problem,omitempty"`       // a broken config.json, say
	Now       int64      `json:"now"`                     // Unix seconds, for showing "… seconds ago"
	// Map is the map of the whole network (mesh.Layout): every machine the pings report, with position and links.
	Map           *mesh.Map `json:"map,omitempty"`
	ArrangeLocked bool      `json:"arrange_locked,omitempty"` // others may not change the transitions here through the map
}

// LayoutResult is the result of a new layout on the map (POST /api/map).
type LayoutResult struct {
	Applied []mesh.Op `json:"applied,omitempty"` // orders done; the page shows them until the mesh report brings them
	Done    []string  `json:"done"`
	Notes   []string  `json:"notes,omitempty"`
	Failed  []string  `json:"errors,omitempty"`
}

// Found is a machine found on the network.
type Found struct {
	Name     string `json:"name"`
	Addr     string `json:"address"`
	Online   bool   `json:"online"`
	Paired   bool   `json:"paired"`
	PairPort int    `json:"pair_port,omitempty"`
}

// PairView is the state of a waiting pairing (this machine shows the code).
type PairView struct {
	State    string   `json:"state"` // empty, waiting, paired, error, canceled
	Code     string   `json:"code,omitempty"`
	Targets  []string `json:"addresses,omitempty"` // what the other machine types in
	Expires  int64    `json:"valid_until,omitempty"`
	Attempts []string `json:"attempts,omitempty"`
	Peer     string   `json:"machine,omitempty"`
	Err      string   `json:"error,omitempty"`
	Replace  bool     `json:"replace,omitempty"` // replaces a machine of the same name paired earlier
}

// JoinReq is the request to join a waiting machine.
type JoinReq struct {
	Target  string `json:"target"`
	Code    string `json:"code"`
	Side    string `json:"side"`
	Replace bool   `json:"replace"`
}

// Joined is the result of a join.
type Joined struct {
	Peer string `json:"machine"`
	Side string `json:"side"`
}

// Unpaired reports whether the other machine heard that it was forgotten.
type Unpaired struct {
	Told bool `json:"told"`
}

// Sent is a sent file.
type Sent struct {
	File  string `json:"file"`
	To    string `json:"to"`
	Bytes int64  `json:"bytes"`
	Ms    int64  `json:"ms"`
}

// Received is a received file.
type Received struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Time  int64  `json:"time"` // Unix seconds
}

// CheckLine is a line of the check.
type CheckLine struct {
	Kind string `json:"kind"` // ok, error, note, info, head
	Text string `json:"text"`
	Fix  string `json:"fix,omitempty"` // the fix for the line, printed below it ("→ …")
}

// Backend is everything the interface needs from the rest.
type Backend interface {
	State(ctx context.Context) State
	// Follow calls emit on every change until ctx ends. If the service is not running, it tries again by itself.
	Follow(ctx context.Context, emit func(State))
	Ping(ctx context.Context) map[string]float64
	// Arrange returns a note when the layout holds here but the neighbor takes it over only later.
	Arrange(ctx context.Context, name, side, there string) (hint string, err error)
	Unpair(ctx context.Context, name string) (Unpaired, error)
	Find(ctx context.Context) ([]Found, error)
	PairWaitStart(ctx context.Context, replace bool) (PairView, error)
	PairWaitView() PairView
	PairWaitCancel()
	PairJoin(ctx context.Context, r JoinReq) (Joined, error)
	// Send sends the file at path; name is the name it arrives with over there.
	Send(ctx context.Context, path, name, to string) (Sent, error)
	Received() ([]Received, error)
	OpenFolder() error
	ToggleDictation(ctx context.Context) (string, error)
	Lock(ctx context.Context) (locked, failed []string, err error)
	// AskMouse lets the desktop ask for mouse and keyboard; State tells how it goes on.
	AskMouse(ctx context.Context) error
	SetEdge(ctx context.Context, what string) error
	// SetPeerEdge gives the transition to name its own mode (seamless, hold, toggle, locked, default).
	SetPeerEdge(ctx context.Context, name, what string) error
	// ApplyLayout sets the transitions in the whole network so that the map with this layout is the setting. moved
	// names the machines a drag moved: then only what touches them changes; empty sets everything that way.
	ApplyLayout(ctx context.Context, pos map[string]mesh.Pos, moved []string) (LayoutResult, error)
	Settings() (config.Config, error)
	SaveSettings(c config.Config) error
	Service(ctx context.Context, action string) error
	Check(ctx context.Context) ([]CheckLine, error)
}

// Server is the web server of the interface.
type Server struct {
	be     Backend
	token  string
	hosts  map[string]bool
	tmpDir string

	authMu   sync.Mutex
	tickets  map[string]time.Time // one-time ticket → valid until
	sessions []string             // session keys, oldest first

	clients atomic.Int64 // open event connections
	mu      sync.Mutex
	last    time.Time // when a page was last connected
}

// NewToken returns a fresh access key.
func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// New builds the server; addr is the address it listens on (host:port), tmpDir the folder for uploads.
func New(be Backend, token, addr, tmpDir string) *Server {
	_, port, _ := net.SplitHostPort(addr)
	hosts := map[string]bool{}
	for _, h := range []string{"127.0.0.1", "localhost", "[::1]"} {
		hosts[h+":"+port] = true
	}
	return &Server{be: be, token: token, hosts: hosts, tmpDir: tmpDir, last: time.Now(), tickets: map[string]time.Time{}}
}

// Ticket returns a fresh one-time ticket for opening a window.
func (s *Server) Ticket() (string, error) {
	t, err := NewToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	for k, until := range s.tickets {
		if now.After(until) {
			delete(s.tickets, k)
		}
	}
	for len(s.tickets) >= maxTickets { // drop any old one; nobody opens a window sixteen times in advance
		for k := range s.tickets {
			delete(s.tickets, k)
			break
		}
	}
	s.tickets[t] = now.Add(ticketTTL)
	return t, nil
}

// takeTicket redeems a ticket: valid, unused and not expired. After that it no longer counts.
func (s *Server) takeTicket(t string) bool {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	for k, until := range s.tickets {
		if subtle.ConstantTimeCompare([]byte(k), []byte(t)) == 1 {
			delete(s.tickets, k)
			return time.Now().Before(until)
		}
	}
	return false
}

// newSession creates a session key; beyond maxSessions the oldest one goes.
func (s *Server) newSession() (string, error) {
	v, err := NewToken()
	if err != nil {
		return "", err
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.sessions = append(s.sessions, v)
	if len(s.sessions) > maxSessions {
		s.sessions = s.sessions[len(s.sessions)-maxSessions:]
	}
	return v, nil
}

func (s *Server) sessionOK(v string) bool {
	if v == "" {
		return false
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	ok := 0
	for _, x := range s.sessions {
		ok |= subtle.ConstantTimeCompare([]byte(x), []byte(v))
	}
	return ok == 1
}

// Clients names the number of connected pages.
func (s *Server) Clients() int { return int(s.clients.Load()) }

// LastSeen names when a page was last connected (now, as long as one is connected).
func (s *Server) LastSeen() time.Time {
	if s.clients.Load() > 0 {
		return time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// URL returns the address to open the page at (with a one-time ticket).
func URL(addr, ticket string) string {
	return "http://" + addr + "/?t=" + url.QueryEscape(ticket)
}

// Time limits of the HTTP server: the header within readHeaderTimeout, and it closes a keep-alive connection without a
// new request after idleTimeout – otherwise another account on the machine could hold any number of connections open
// with refused requests. There is deliberately no read or write limit for the whole request: uploading large files and
// the event stream (/api/events) take as long as they take.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 60 * time.Second
)

// HTTPServer returns the HTTP server of the interface with handler and time limits.
func (s *Server) HTTPServer() *http.Server { return s.httpServer(readHeaderTimeout, idleTimeout) }

func (s *Server) httpServer(readHeader, idle time.Duration) *http.Server {
	return &http.Server{Handler: s.Handler(), ReadHeaderTimeout: readHeader, IdleTimeout: idle}
}

// Handler returns the handler of the server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", s.static(sub))
	api := func(method, path string, h func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(method+" /api/"+path, h)
	}
	api("GET", "state", s.state)
	api("GET", "events", s.events)
	api("GET", "ping", s.ping)
	api("POST", "arrange", s.arrange)
	api("POST", "map", s.applyLayout)
	api("POST", "unpair", s.unpair)
	api("GET", "find", s.find)
	api("POST", "pair/wait", s.pairWaitStart)
	api("GET", "pair/wait", s.pairWaitView)
	api("DELETE", "pair/wait", s.pairWaitCancel)
	api("POST", "pair/join", s.pairJoin)
	api("POST", "send", s.send)
	api("GET", "received", s.received)
	api("POST", "folder", s.openFolder)
	api("POST", "dictation", s.dictation)
	api("POST", "lock", s.lock)
	api("POST", "mouse", s.askMouse)
	api("POST", "edge", s.edge)
	api("GET", "settings", s.settings)
	api("PUT", "settings", s.saveSettings)
	api("POST", "service", s.service)
	api("GET", "check", s.check)
	return s.guard(mux)
}

// guard checks host, key and, for changing requests, header and origin.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Headers for every answer, refusals too: Cross-Origin-Resource-Policy keeps foreign web pages from embedding page,
		// script or icon as <img>/<script> and telling from the load that seamwalk runs here.
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		if !s.hosts[r.Host] {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if r.Method == http.MethodPost && r.URL.Path == "/api/ticket" { // only `seamwalk gui` with a proof over the permanent key
			s.issueTicket(w, r)
			return
		}
		if t := r.URL.Query().Get("t"); t != "" && r.Method == http.MethodGet && !api {
			if !s.takeTicket(t) {
				denyPage(w)
				return
			}
			v, err := s.newSession()
			if err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			// The key is in the fragment: the browser never sends it to a server, the page puts it into its session
			// storage (this port only) and removes it from the address.
			http.Redirect(w, r, "/#s="+v, http.StatusSeeOther)
			return
		}
		if !api { // page, script, style and icon hold nothing secret
			next.ServeHTTP(w, r)
			return
		}
		v := r.Header.Get(SessionHeader)
		if v == "" && r.Method == http.MethodGet && r.URL.Path == "/api/events" {
			v = r.URL.Query().Get("s") // EventSource cannot set headers
		}
		if !s.sessionOK(v) {
			fail(w, http.StatusForbidden, errors.New("no valid access – open the window again with \"seamwalk gui\""))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Seamwalk") != "1" {
				http.Error(w, "header X-Seamwalk missing", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "foreign origin", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// proofOK checks the proof of a ticket request: a valid nonce and an HMAC with the own permanent key.
func (s *Server) proofOK(nonce, got string) bool {
	return validNonce(nonce) && got != "" && hmac.Equal([]byte(got), []byte(TicketProof(s.token, nonce)))
}

// issueTicket hands out a one-time ticket for a proof over a fresh nonce and proves with the same nonce that it is the
// server with this key.
func (s *Server) issueTicket(w http.ResponseWriter, r *http.Request) {
	nonce := r.Header.Get(NonceHeader)
	if !s.proofOK(nonce, r.Header.Get(ProofHeader)) {
		fail(w, http.StatusForbidden, errors.New("wrong proof"))
		return
	}
	t, err := s.Ticket()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]string{"ticket": t, "proof": ServerProof(s.token, nonce)})
}

// denyPage tells in the browser how to open the interface.
func denyPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	io.WriteString(w, `<!doctype html><meta charset=utf-8><title>seamwalk</title><body style="font:16px system-ui;padding:3rem"><h1>Open through seamwalk only</h1><p>This link worked only once. Open the interface with <code>seamwalk gui</code>.</p>`)
}

func (s *Server) static(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if ct := mime.TypeByExtension(filepath.Ext(p)); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.Write(data)
	})
}

// ---- Answers ----

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, fmt.Errorf("unreadable request: %w", err))
		return false
	}
	return true
}

func ctxTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// ---- Events ----

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 5*time.Second)
	defer cancel()
	writeJSON(w, s.be.State(ctx))
}

func (s *Server) ping(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 6*time.Second)
	defer cancel()
	writeJSON(w, s.be.Ping(ctx))
}

// events sends the state as server-sent events: once at once, then on every change.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, errors.New("no streaming possible"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	s.clients.Add(1)
	defer func() {
		s.mu.Lock()
		s.last = time.Now()
		s.mu.Unlock()
		s.clients.Add(-1)
	}()
	ctx := r.Context()
	out := make(chan State, 4)
	go s.be.Follow(ctx, func(st State) {
		select {
		case out <- st:
		case <-ctx.Done():
		default: // a slow reader misses intermediate states
		}
	})
	fmt.Fprint(w, "retry: 2000\n\n")
	fl.Flush()
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case st := <-out:
			b, _ := json.Marshal(st)
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-beat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			fl.Flush()
		}
	}
}

// ---- Layout and machines ----

func (s *Server) arrange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Side string `json:"side"`
		// There is the edge of the other machine this machine is at; empty = opposite (otherwise across a corner).
		There string `json:"there"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := ctxTimeout(r, 15*time.Second)
	defer cancel()
	hint, err := s.be.Arrange(ctx, in.Name, in.Side, in.There)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]any{"state": s.be.State(ctx), "note": hint})
}

// applyLayout takes the new layout of all machines on the map ({"layout": {"name": {"x":…, "y":…}}, "moved": ["name"]}).
func (s *Server) applyLayout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Pos   map[string]mesh.Pos `json:"layout"`
		Moved []string            `json:"moved"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Pos) == 0 || len(in.Pos) > mesh.MaxEntries+mesh.MaxEntries*mesh.MaxLinks || len(in.Moved) > len(in.Pos) {
		fail(w, http.StatusBadRequest, errors.New("invalid layout"))
		return
	}
	ctx, cancel := ctxTimeout(r, 60*time.Second)
	defer cancel()
	res, err := s.be.ApplyLayout(ctx, in.Pos, in.Moved)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]any{"state": s.be.State(ctx), "result": res})
}

func (s *Server) unpair(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := ctxTimeout(r, 15*time.Second)
	defer cancel()
	res, err := s.be.Unpair(ctx, in.Name)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) find(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 12*time.Second)
	defer cancel()
	found, err := s.be.Find(ctx)
	if err != nil {
		// Not an error of the interface: searching just does not work here (without avahi, say). The page says so and
		// offers the address; a 500 would show as an error in the browser console on every visit to "Pair".
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	if found == nil {
		found = []Found{}
	}
	writeJSON(w, found)
}

// ---- Pairing ----

func (s *Server) pairWaitStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Replace bool `json:"replace"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // no body: no replace
		return
	}
	v, err := s.be.PairWaitStart(context.WithoutCancel(r.Context()), in.Replace)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) pairWaitView(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.be.PairWaitView())
}

func (s *Server) pairWaitCancel(w http.ResponseWriter, r *http.Request) {
	s.be.PairWaitCancel()
	writeJSON(w, s.be.PairWaitView())
}

func (s *Server) pairJoin(w http.ResponseWriter, r *http.Request) {
	var in JoinReq
	if !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := ctxTimeout(r, 40*time.Second)
	defer cancel()
	res, err := s.be.PairJoin(ctx, in)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, res)
}

// ---- Files ----

// send takes a file as multipart (field "file", optionally "to"), puts it briefly into the upload folder and sends
// it.
func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("expected a form with a file"))
		return
	}
	var to, tmpPath, name string
	var tmpRoot string
	defer func() {
		if tmpRoot != "" {
			os.RemoveAll(tmpRoot)
		}
	}()
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		switch part.FormName() {
		case "to":
			b, _ := io.ReadAll(io.LimitReader(part, 256))
			to = strings.TrimSpace(string(b))
		case "file":
			name = filepath.Base(part.FileName())
			if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
				fail(w, http.StatusBadRequest, errors.New("the file has no name"))
				return
			}
			if err := os.MkdirAll(s.tmpDir, 0o700); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			// A folder of its own per upload: the file keeps its name, so it arrives over there with the right one.
			if tmpRoot, err = os.MkdirTemp(s.tmpDir, "up-"); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			tmpPath = filepath.Join(tmpRoot, name)
			f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
			if err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			_, err = io.Copy(f, part)
			f.Close()
			if err != nil {
				fail(w, http.StatusBadRequest, fmt.Errorf("upload aborted: %w", err))
				return
			}
		}
		// "to" comes before "file" in the form (the page keeps the order); after the file it stops.
		if tmpPath != "" {
			break
		}
	}
	if tmpPath == "" {
		fail(w, http.StatusBadRequest, errors.New("no file in the form"))
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
	defer cancel()
	res, err := s.be.Send(ctx, tmpPath, name, to)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) received(w http.ResponseWriter, r *http.Request) {
	list, err := s.be.Received()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []Received{}
	}
	writeJSON(w, list)
}

func (s *Server) openFolder(w http.ResponseWriter, r *http.Request) {
	if err := s.be.OpenFolder(); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// ---- Controls ----

func (s *Server) dictation(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 60*time.Second)
	defer cancel()
	msg, err := s.be.ToggleDictation(ctx)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]string{"text": msg})
}

func (s *Server) lock(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 20*time.Second)
	defer cancel()
	locked, failed, err := s.be.Lock(ctx)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string][]string{"locked": nonNil(locked), "failed": nonNil(failed)})
}

// askMouse lets the desktop ask the user for mouse and keyboard; the page has explained its dialogs before.
func (s *Server) askMouse(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 5*time.Second)
	defer cancel()
	if err := s.be.AskMouse(ctx); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) edge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		What string `json:"what"`
		Peer string `json:"neighbor"` // set: only the transition to this machine
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	set := func() error { return s.be.SetEdge(ctx, in.What) }
	if in.Peer != "" {
		set = func() error { return s.be.SetPeerEdge(ctx, in.Peer, in.What) }
	}
	if err := set(); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, s.be.State(ctx))
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	c, err := s.be.Settings()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var c config.Config
	if !readJSON(w, r, &c) {
		return
	}
	if err := s.be.SaveSettings(c); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) service(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := ctxTimeout(r, 20*time.Second)
	defer cancel()
	if err := s.be.Service(ctx, in.Action); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	time.Sleep(600 * time.Millisecond) // give the service a moment before the page asks for the state
	writeJSON(w, s.be.State(ctx))
}

func (s *Server) check(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxTimeout(r, 40*time.Second)
	defer cancel()
	lines, err := s.be.Check(ctx)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, lines)
}
