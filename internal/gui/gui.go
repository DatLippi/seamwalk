// Package gui ist die grafische Oberfläche von seamwalk: ein kleiner Webserver, der nur auf der eigenen Maschine
// (127.0.0.1) lauscht und die Seite aus dem Binary ausliefert. Er kennt weder den Dienst noch die Vertrauensliste
// selbst, sondern spricht über die Schnittstelle Backend – die setzt cmd/seamwalk um. So lässt sich alles gegen eine
// Nachbildung testen.
//
// Schutz: Ein Fenster öffnet sich mit einem Einmal-Ticket (?t=…, zwei Minuten gültig). Der Server tauscht es gegen
// einen Sitzungsschlüssel, den die Seite nur im eigenen Seitenspeicher hält und bei jeder Anfrage im Kopf
// X-Seamwalk-Sitzung mitschickt. Ein Cookie gibt es nicht: Browser schicken Cookies an jeden Port derselben Adresse,
// also auch an fremde Programme auf 127.0.0.1. Den Dauer-Schlüssel kennt nur der Befehl `seamwalk gui` (gui.json,
// 0600); er holt damit neue Tickets (POST /api/ticket). Der Schlüssel selbst geht dabei nie über die Leitung: Der
// Befehl schickt eine frische Nonce und einen Beleg HMAC(Schlüssel, Nonce), der Server antwortet mit Ticket und einem
// eigenen Beweis über dieselbe Nonce (anderes Etikett). Ein fremdes Programm, das nach einem Absturz den alten Port
// belegt, bekommt so nichts Verwertbares und kann sich nicht als Oberfläche ausgeben. Der Host-Kopf muss die eigene
// Adresse sein (gegen DNS-Rebinding); ändernde Anfragen brauchen den Kopf X-Seamwalk und, falls vorhanden, einen
// passenden Origin (gegen fremde Webseiten im selben Browser). Jede Antwort trägt Cross-Origin-Resource-Policy
// same-origin, damit fremde Seiten die Oberfläche nicht einbinden und so erkennen; untätige Verbindungen schließt der
// Server nach idleTimeout.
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
	"github.com/datlippi/seamwalk/internal/netz"
)

//go:embed web
var webFS embed.FS

// Icon ist das Programmsymbol (SVG), dasselbe wie im Fenster und im App-Starter.
func Icon() []byte {
	b, _ := webFS.ReadFile("web/icon.svg")
	return b
}

// Köpfe des Zugangs.
const (
	SessionHeader = "X-Seamwalk-Sitzung" // Sitzungsschlüssel der Seite
	NonceHeader   = "X-Seamwalk-Nonce"   // frische Nonce von `seamwalk gui`, nur für POST /api/ticket
	ProofHeader   = "X-Seamwalk-Beleg"   // TicketProof über die Nonce, nur für POST /api/ticket
)

// Etiketten der beiden Beweise: Ein Beleg des Befehls taugt so nie als Beweis des Servers und umgekehrt.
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

// TicketProof ist der Beleg, mit dem `seamwalk gui` ein Ticket holt: HMAC-SHA256 mit dem Dauer-Schlüssel über die Nonce.
func TicketProof(token, nonce string) string { return proof(ticketLabel, token, nonce) }

// ServerProof ist der Beweis des Servers in der Antwort auf POST /api/ticket: Er kennt den Dauer-Schlüssel.
func ServerProof(token, nonce string) string { return proof(serverLabel, token, nonce) }

// NewNonce liefert eine frische Nonce für POST /api/ticket.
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

// Grenzen des Zugangs.
const (
	ticketTTL   = 2 * time.Minute
	maxTickets  = 16
	maxSessions = 16
)

// Neighbour ist ein gekoppelter Rechner auf der Karte.
type Neighbour struct {
	Name   string `json:"name"`
	Side   string `json:"seite"`
	Online bool   `json:"erreichbar"`
	Seat   bool   `json:"platz,omitempty"`
	Addr   string `json:"adresse,omitempty"`
	Port   int    `json:"port,omitempty"`
	Edge   string `json:"kante,omitempty"`    // eigener Modus des Übergangs dorthin; leer = wie alle
	Open   bool   `json:"offen"`              // der Übergang ist gerade offen (nur bei laufendem Dienst)
	There  string `json:"drueben,omitempty"`  // über Eck: Kante, an der dieser Rechner drüben steht; leer = gegenüber
	Drift  string `json:"abgleich,omitempty"` // sieht die Anordnung anders (Text aus seamwalk nachbarn)
	Why    string `json:"grund,omitempty"`    // warum er nicht erreichbar ist (vom Dienst)
	Away   bool   `json:"abseits,omitempty"`  // auf der Karte nicht benachbart: Übergang zu, Kopplung bleibt
}

// State ist, was die Seite von „jetzt“ wissen muss.
type State struct {
	Running    bool        `json:"dienst"`      // läuft der seamwalk-Dienst
	Unit       string      `json:"einheit"`     // systemd-Zustand des Dienstes: aktiv, inaktiv, unbekannt
	Name       string      `json:"rechner"`     // dieser Rechner
	Seat       bool        `json:"platz"`       // Platz-Rechner
	Desktop    string      `json:"desktop"`     // erkannter Desktop
	Net        string      `json:"netz"`        // lan oder tailscale
	Edge       string      `json:"kante"`       // nahtlos, halten, umschalten
	EdgeOpen   bool        `json:"kante_offen"` // gerade offen
	Active     string      `json:"aktiv"`       // wer die Maus hat
	Mic        string      `json:"mikro"`       // Mikro-Modus
	Dictation  string      `json:"diktat"`      // ruhig, aufnehmen, …
	Neighbours []Neighbour `json:"nachbarn"`    //
	ClipSent   int         `json:"zwischenablage_gesendet"`
	ClipRecv   int         `json:"zwischenablage_empfangen"`
	Version    string      `json:"version"`
	Brake      string      `json:"notbremse"`         // Text zur Notbremse
	BrakeOn    bool        `json:"notbremse_an"`      // ist eine Notbremse eingestellt
	Problem    string      `json:"problem,omitempty"` // etwa kaputte config.json
	Now        int64       `json:"jetzt"`             // Unix-Sekunden, für die Anzeige „vor … Sekunden“
	// Map ist die Karte des ganzen Netzes (netz.Layout): alle Rechner, die die Pings melden, mit Lage und Übergängen.
	Map           *netz.Map `json:"karte,omitempty"`
	ArrangeLocked bool      `json:"anordnung_sperren,omitempty"` // andere dürfen die Übergänge hier nicht über die Karte umstellen
}

// LayoutResult ist das Ergebnis einer neuen Lage auf der Karte (POST /api/karte).
type LayoutResult struct {
	Applied []netz.Op `json:"umgestellt,omitempty"` // erledigte Aufträge; die Seite zeigt sie, bis die Netzmeldung sie bringt
	Done    []string  `json:"erledigt"`
	Notes   []string  `json:"hinweise,omitempty"`
	Failed  []string  `json:"fehler,omitempty"`
}

// Found ist ein im Netz gefundener Rechner.
type Found struct {
	Name     string `json:"name"`
	Addr     string `json:"adresse"`
	Online   bool   `json:"erreichbar"`
	Paired   bool   `json:"gekoppelt"`
	PairPort int    `json:"kopplungs_port,omitempty"`
}

// PairView ist der Stand einer wartenden Kopplung (dieser Rechner zeigt den Code).
type PairView struct {
	State    string   `json:"zustand"` // leer, wartet, gekoppelt, fehler, abgebrochen
	Code     string   `json:"code,omitempty"`
	Targets  []string `json:"adressen,omitempty"` // was der andere Rechner eintippt
	Expires  int64    `json:"gueltig_bis,omitempty"`
	Attempts []string `json:"versuche,omitempty"`
	Peer     string   `json:"rechner,omitempty"`
	Err      string   `json:"fehler,omitempty"`
	Replace  bool     `json:"ersetzen,omitempty"` // ersetzt einen gleichnamigen, früher gekoppelten Rechner
}

// JoinReq ist die Anfrage, einem wartenden Rechner beizutreten.
type JoinReq struct {
	Target  string `json:"ziel"`
	Code    string `json:"code"`
	Side    string `json:"seite"`
	Replace bool   `json:"ersetzen"`
}

// Joined ist das Ergebnis eines Beitritts.
type Joined struct {
	Peer string `json:"rechner"`
	Side string `json:"seite"`
}

// Unpaired meldet, ob der andere Rechner das Vergessen mitbekommen hat.
type Unpaired struct {
	Told bool `json:"gemeldet"`
}

// Sent ist eine gesendete Datei.
type Sent struct {
	File  string `json:"datei"`
	To    string `json:"an"`
	Bytes int64  `json:"bytes"`
	Ms    int64  `json:"ms"`
}

// Received ist eine empfangene Datei.
type Received struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Time  int64  `json:"zeit"` // Unix-Sekunden
}

// CheckLine ist eine Zeile der Prüfung.
type CheckLine struct {
	Kind string `json:"art"` // ok, fehler, hinweis, info, kopf
	Text string `json:"text"`
}

// Backend ist alles, was die Oberfläche vom Rest braucht.
type Backend interface {
	State(ctx context.Context) State
	// Follow ruft emit bei jeder Änderung auf, bis ctx endet. Läuft der Dienst nicht, versucht es von selbst neu.
	Follow(ctx context.Context, emit func(State))
	Ping(ctx context.Context) map[string]float64
	// Arrange liefert einen Hinweis, wenn die Anordnung hier gilt, der Nachbar sie aber erst später übernimmt.
	Arrange(ctx context.Context, name, side, there string) (hint string, err error)
	Unpair(ctx context.Context, name string) (Unpaired, error)
	Find(ctx context.Context) ([]Found, error)
	PairWaitStart(ctx context.Context, replace bool) (PairView, error)
	PairWaitView() PairView
	PairWaitCancel()
	PairJoin(ctx context.Context, r JoinReq) (Joined, error)
	// Send schickt die Datei unter path; name ist der Name, mit dem sie drüben ankommt.
	Send(ctx context.Context, path, name, to string) (Sent, error)
	Received() ([]Received, error)
	OpenFolder() error
	ToggleDictation(ctx context.Context) (string, error)
	Lock(ctx context.Context) (locked, failed []string, err error)
	SetEdge(ctx context.Context, what string) error
	// SetPeerEdge gibt dem Übergang zu name einen eigenen Modus (nahtlos, halten, umschalten, gesperrt, standard).
	SetPeerEdge(ctx context.Context, name, what string) error
	// ApplyLayout stellt die Übergänge im ganzen Netz so, dass die Karte mit dieser Lage die Einstellung ist. moved
	// nennt die Rechner, die ein Zug bewegt hat: Dann ändert sich nur, was sie berührt; leer stellt alles so.
	ApplyLayout(ctx context.Context, pos map[string]netz.Pos, moved []string) (LayoutResult, error)
	Settings() (config.Config, error)
	SaveSettings(c config.Config) error
	Service(ctx context.Context, action string) error
	Check(ctx context.Context) ([]CheckLine, error)
}

// Server ist der Webserver der Oberfläche.
type Server struct {
	be     Backend
	token  string
	hosts  map[string]bool
	tmpDir string

	authMu   sync.Mutex
	tickets  map[string]time.Time // Einmal-Ticket → gültig bis
	sessions []string             // Sitzungsschlüssel, älteste zuerst

	clients atomic.Int64 // offene Ereignis-Verbindungen
	mu      sync.Mutex
	last    time.Time // wann zuletzt eine Seite verbunden war
}

// NewToken liefert einen frischen Zugangsschlüssel.
func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// New baut den Server; addr ist die Adresse, auf der er lauscht (host:port), tmpDir der Ordner für Hochgeladenes.
func New(be Backend, token, addr, tmpDir string) *Server {
	_, port, _ := net.SplitHostPort(addr)
	hosts := map[string]bool{}
	for _, h := range []string{"127.0.0.1", "localhost", "[::1]"} {
		hosts[h+":"+port] = true
	}
	return &Server{be: be, token: token, hosts: hosts, tmpDir: tmpDir, last: time.Now(), tickets: map[string]time.Time{}}
}

// Ticket liefert ein frisches Einmal-Ticket zum Öffnen eines Fensters.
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
	for len(s.tickets) >= maxTickets { // beliebiges altes weg; ein Fenster öffnet man nicht sechzehnmal auf Vorrat
		for k := range s.tickets {
			delete(s.tickets, k)
			break
		}
	}
	s.tickets[t] = now.Add(ticketTTL)
	return t, nil
}

// takeTicket löst ein Ticket ein: gültig, unbenutzt und nicht abgelaufen. Danach gilt es nicht mehr.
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

// newSession legt einen Sitzungsschlüssel an; über maxSessions fällt der älteste weg.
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

// Clients nennt die Zahl der verbundenen Seiten.
func (s *Server) Clients() int { return int(s.clients.Load()) }

// LastSeen nennt, wann zuletzt eine Seite verbunden war (jetzt, solange eine verbunden ist).
func (s *Server) LastSeen() time.Time {
	if s.clients.Load() > 0 {
		return time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// URL liefert die Adresse, unter der man die Seite öffnet (mit Einmal-Ticket).
func URL(addr, ticket string) string {
	return "http://" + addr + "/?t=" + url.QueryEscape(ticket)
}

// Zeitgrenzen des HTTP-Servers: Kopf binnen readHeaderTimeout, und eine Keep-alive-Verbindung ohne neue Anfrage
// schließt er nach idleTimeout – sonst hielte ein anderes Konto auf der Maschine mit abgewiesenen Anfragen beliebig
// viele Verbindungen offen. Eine Lese- oder Schreibgrenze für die ganze Anfrage gibt es bewusst nicht: Hochladen
// großer Dateien und der Ereignisstrom (/api/ereignisse) dauern beliebig lange.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 60 * time.Second
)

// HTTPServer liefert den HTTP-Server der Oberfläche mit Handler und Zeitgrenzen.
func (s *Server) HTTPServer() *http.Server { return s.httpServer(readHeaderTimeout, idleTimeout) }

func (s *Server) httpServer(readHeader, idle time.Duration) *http.Server {
	return &http.Server{Handler: s.Handler(), ReadHeaderTimeout: readHeader, IdleTimeout: idle}
}

// Handler liefert den Handler des Servers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", s.static(sub))
	api := func(method, path string, h func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(method+" /api/"+path, h)
	}
	api("GET", "zustand", s.state)
	api("GET", "ereignisse", s.events)
	api("GET", "pingen", s.ping)
	api("POST", "anordnen", s.arrange)
	api("POST", "karte", s.applyLayout)
	api("POST", "entkoppeln", s.unpair)
	api("GET", "finden", s.find)
	api("POST", "koppeln/warten", s.pairWaitStart)
	api("GET", "koppeln/warten", s.pairWaitView)
	api("DELETE", "koppeln/warten", s.pairWaitCancel)
	api("POST", "koppeln/beitreten", s.pairJoin)
	api("POST", "senden", s.send)
	api("GET", "empfangen", s.received)
	api("POST", "ordner", s.openFolder)
	api("POST", "diktat", s.dictation)
	api("POST", "sperren", s.lock)
	api("POST", "kante", s.edge)
	api("GET", "einstellungen", s.settings)
	api("PUT", "einstellungen", s.saveSettings)
	api("POST", "dienst", s.service)
	api("GET", "pruefen", s.check)
	return s.guard(mux)
}

// guard prüft Host, Schlüssel und bei ändernden Anfragen Kopf und Origin.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Köpfe für jede Antwort, auch für Absagen: Cross-Origin-Resource-Policy hält fremde Webseiten davon ab, Seite,
		// Skript oder Symbol als <img>/<script> einzubinden und am Laden zu erkennen, dass hier seamwalk läuft.
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		if !s.hosts[r.Host] {
			http.Error(w, "falscher Host", http.StatusForbidden)
			return
		}
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if r.Method == http.MethodPost && r.URL.Path == "/api/ticket" { // nur `seamwalk gui` mit Beleg über den Dauer-Schlüssel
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
			// Der Schlüssel steht im Fragment: Der Browser schickt es nie an einen Server, die Seite legt es in ihren
			// Seitenspeicher (nur dieser Port) und entfernt es aus der Adresse.
			http.Redirect(w, r, "/#s="+v, http.StatusSeeOther)
			return
		}
		if !api { // Seite, Skript, Stil und Symbol enthalten nichts Geheimes
			next.ServeHTTP(w, r)
			return
		}
		v := r.Header.Get(SessionHeader)
		if v == "" && r.Method == http.MethodGet && r.URL.Path == "/api/ereignisse" {
			v = r.URL.Query().Get("s") // EventSource kann keine Köpfe setzen
		}
		if !s.sessionOK(v) {
			fail(w, http.StatusForbidden, errors.New("kein gültiger Zugang – Fenster neu öffnen mit „seamwalk gui“"))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Seamwalk") != "1" {
				http.Error(w, "Kopf X-Seamwalk fehlt", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "fremder Ursprung", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// proofOK prüft den Beleg einer Ticket-Anfrage: gültige Nonce und HMAC mit dem eigenen Dauer-Schlüssel.
func (s *Server) proofOK(nonce, got string) bool {
	return validNonce(nonce) && got != "" && hmac.Equal([]byte(got), []byte(TicketProof(s.token, nonce)))
}

// issueTicket gibt gegen einen Beleg über eine frische Nonce ein Einmal-Ticket aus und beweist mit derselben Nonce, dass
// es der Server mit diesem Schlüssel ist.
func (s *Server) issueTicket(w http.ResponseWriter, r *http.Request) {
	nonce := r.Header.Get(NonceHeader)
	if !s.proofOK(nonce, r.Header.Get(ProofHeader)) {
		fail(w, http.StatusForbidden, errors.New("falscher Beleg"))
		return
	}
	t, err := s.Ticket()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]string{"ticket": t, "beweis": ServerProof(s.token, nonce)})
}

// denyPage sagt im Browser, wie man die Oberfläche öffnet.
func denyPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	io.WriteString(w, `<!doctype html><meta charset=utf-8><title>seamwalk</title><body style="font:16px system-ui;padding:3rem"><h1>Zugang nur über seamwalk</h1><p>Dieser Link galt nur einmal. Die Oberfläche öffnet man mit <code>seamwalk gui</code>.</p>`)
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

// ---- Antworten ----

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"fehler": err.Error()})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, fmt.Errorf("unlesbare Anfrage: %w", err))
		return false
	}
	return true
}

func ctxTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// ---- Ereignisse ----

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

// events liefert den Zustand als Server-Sent-Events: sofort einmal, dann bei jeder Änderung.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, errors.New("keine Datenströme möglich"))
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
		default: // langsamer Leser verpasst Zwischenstände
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
			fmt.Fprint(w, ": herzschlag\n\n")
			fl.Flush()
		}
	}
}

// ---- Anordnung und Rechner ----

func (s *Server) arrange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Side string `json:"seite"`
		// There ist die Kante, an der dieser Rechner drüben steht; leer = gegenüber (über Eck sonst).
		There string `json:"drueben"`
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
	writeJSON(w, map[string]any{"zustand": s.be.State(ctx), "hinweis": hint})
}

// applyLayout nimmt die neue Lage aller Rechner der Karte ({"lage": {"name": {"x":…, "y":…}}, "bewegt": ["name"]}).
func (s *Server) applyLayout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Pos   map[string]netz.Pos `json:"lage"`
		Moved []string            `json:"bewegt"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Pos) == 0 || len(in.Pos) > netz.MaxEntries+netz.MaxEntries*netz.MaxLinks || len(in.Moved) > len(in.Pos) {
		fail(w, http.StatusBadRequest, errors.New("ungültige Lage"))
		return
	}
	ctx, cancel := ctxTimeout(r, 60*time.Second)
	defer cancel()
	res, err := s.be.ApplyLayout(ctx, in.Pos, in.Moved)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]any{"zustand": s.be.State(ctx), "ergebnis": res})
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
		// Kein Fehler der Oberfläche: Die Suche geht hier nur nicht (etwa ohne avahi). Die Seite sagt es und bietet die
		// Adresse an; ein 500 stünde bei jedem Besuch von „Koppeln“ als Fehler in der Browser-Konsole.
		writeJSON(w, map[string]string{"fehler": err.Error()})
		return
	}
	if found == nil {
		found = []Found{}
	}
	writeJSON(w, found)
}

// ---- Koppeln ----

func (s *Server) pairWaitStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Replace bool `json:"ersetzen"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // ohne Inhalt: ohne Ersetzen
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

// ---- Dateien ----

// send nimmt eine Datei als multipart entgegen (Feld „datei“, optional „an“), legt sie kurz im Zwischenordner ab
// und schickt sie.
func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("erwartet wird ein Formular mit einer Datei"))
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
		case "an":
			b, _ := io.ReadAll(io.LimitReader(part, 256))
			to = strings.TrimSpace(string(b))
		case "datei":
			name = filepath.Base(part.FileName())
			if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
				fail(w, http.StatusBadRequest, errors.New("die Datei hat keinen Namen"))
				return
			}
			if err := os.MkdirAll(s.tmpDir, 0o700); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			// Eigener Ordner je Upload: Die Datei behält ihren Namen, so kommt sie drüben mit dem richtigen an.
			if tmpRoot, err = os.MkdirTemp(s.tmpDir, "hoch-"); err != nil {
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
				fail(w, http.StatusBadRequest, fmt.Errorf("Hochladen abgebrochen: %w", err))
				return
			}
		}
		// „an“ steht im Formular vor „datei“ (die Seite hält die Reihenfolge ein); nach der Datei ist Schluss.
		if tmpPath != "" {
			break
		}
	}
	if tmpPath == "" {
		fail(w, http.StatusBadRequest, errors.New("keine Datei im Formular"))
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

// ---- Bedienung ----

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
	writeJSON(w, map[string][]string{"gesperrt": nonNil(locked), "fehlgeschlagen": nonNil(failed)})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) edge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		What string `json:"was"`
		Peer string `json:"nachbar"` // gesetzt: nur der Übergang zu diesem Rechner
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
		Action string `json:"aktion"`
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
	time.Sleep(600 * time.Millisecond) // dem Dienst einen Augenblick geben, bevor die Seite den Zustand fragt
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
