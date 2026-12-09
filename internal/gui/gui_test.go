package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
)

// fake ist ein Backend, das jeden Aufruf zählt.
type fake struct {
	mu          sync.Mutex
	calls       int
	arranged    [][2]string
	sent        []string // name:inhalt
	sentTo      string
	sendErr     error
	cfg         config.Config
	edge        string
	waitReplace bool
	follow      chan State
}

func (f *fake) hit() { f.mu.Lock(); f.calls++; f.mu.Unlock() }
func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fake) State(context.Context) State {
	f.hit()
	return State{Running: true, Name: "rechner-a", Neighbours: []Neighbour{}}
}
func (f *fake) Follow(ctx context.Context, emit func(State)) {
	f.hit()
	emit(State{Running: true, Name: "rechner-a", Active: "rechner-b"})
	for {
		select {
		case <-ctx.Done():
			return
		case st := <-f.follow:
			emit(st)
		}
	}
}
func (f *fake) Ping(context.Context) map[string]float64 {
	f.hit()
	return map[string]float64{"rechner-b": 1.5}
}
func (f *fake) Arrange(_ context.Context, name, side string) error {
	f.hit()
	f.arranged = append(f.arranged, [2]string{name, side})
	if side == "kaputt" {
		return errors.New("so nicht")
	}
	return nil
}
func (f *fake) Unpair(context.Context, string) (Unpaired, error) {
	f.hit()
	return Unpaired{Told: true}, nil
}
func (f *fake) Find(context.Context) ([]Found, error) { f.hit(); return nil, nil }
func (f *fake) PairWaitStart(_ context.Context, r WaitReq) (PairView, error) {
	f.hit()
	f.mu.Lock()
	f.waitReplace = r.Replace
	f.mu.Unlock()
	return PairView{State: "wartet", Code: "123456", Replace: r.Replace}, nil
}
func (f *fake) PairWaitView() PairView { f.hit(); return PairView{} }
func (f *fake) PairWaitCancel()        { f.hit() }
func (f *fake) PairJoin(context.Context, JoinReq) (Joined, error) {
	f.hit()
	return Joined{Peer: "rechner-b", Side: "links"}, nil
}
func (f *fake) Send(_ context.Context, path, name, to string) (Sent, error) {
	f.hit()
	b, err := os.ReadFile(path)
	if err != nil {
		return Sent{}, err
	}
	f.mu.Lock()
	f.sent = append(f.sent, name+":"+string(b))
	f.sentTo = to
	f.mu.Unlock()
	if f.sendErr != nil {
		return Sent{}, f.sendErr
	}
	return Sent{File: name, To: "rechner-b", Bytes: int64(len(b))}, nil
}
func (f *fake) Received() ([]Received, error)                    { f.hit(); return nil, nil }
func (f *fake) OpenFolder() error                                { f.hit(); return nil }
func (f *fake) ToggleDictation(context.Context) (string, error)  { f.hit(); return "ok", nil }
func (f *fake) Lock(context.Context) ([]string, []string, error) { f.hit(); return nil, nil, nil }
func (f *fake) SetEdge(_ context.Context, w string) error        { f.hit(); f.edge = w; return nil }
func (f *fake) SetPeerEdge(_ context.Context, n, w string) error {
	f.hit()
	f.edge = n + ":" + w
	return nil
}
func (f *fake) Settings() (config.Config, error)      { f.hit(); return f.cfg, nil }
func (f *fake) SaveSettings(c config.Config) error    { f.hit(); f.cfg = c; return c.Validate() }
func (f *fake) Service(context.Context, string) error { f.hit(); return nil }
func (f *fake) Check(context.Context) ([]CheckLine, error) {
	f.hit()
	return []CheckLine{{Kind: "ok", Text: "x"}}, nil
}

const testToken = "geheim-schluessel"

func newTest(t *testing.T) (*Server, *fake, *httptest.Server) {
	t.Helper()
	be := &fake{cfg: config.Default("rechner-a"), follow: make(chan State, 4)}
	ts := httptest.NewUnstartedServer(nil)
	addr := ts.Listener.Addr().String()
	srv := New(be, testToken, addr, t.TempDir())
	ts.Config.Handler = srv.Handler()
	ts.Start()
	t.Cleanup(ts.Close)
	return srv, be, ts
}

// do schickt eine Anfrage mit frei wählbaren Köpfen.
func do(t *testing.T, ts *httptest.Server, method, path string, body io.Reader, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// authed sind die Köpfe einer erlaubten, ändernden Anfrage.
func authed() map[string]string {
	return map[string]string{"Cookie": CookieName + "=" + testToken, "X-Seamwalk": "1"}
}

func TestStaticAssetsServed(t *testing.T) {
	_, _, ts := newTest(t)
	for path, want := range map[string]string{"/": "<title>seamwalk</title>", "/app.js": "api('GET'", "/app.css": "--accent", "/icon.svg": "<svg"} {
		res := do(t, ts, "GET", path, nil, authed())
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !strings.Contains(string(b), want) {
			t.Errorf("%s: %d, enthält %q nicht", path, res.StatusCode, want)
		}
	}
	if res := do(t, ts, "GET", "/gibt-es-nicht", nil, authed()); res.StatusCode != 404 {
		t.Errorf("unbekannter Pfad: %d, erwartet 404", res.StatusCode)
	}
}

func TestTokenInURLSetsCookieAndRedirects(t *testing.T) {
	_, _, ts := newTest(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(ts.URL + "/?t=" + testToken)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("erwartet Umleitung auf /, bekam %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	var got *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == CookieName {
			got = c
		}
	}
	if got == nil || got.Value != testToken || !got.HttpOnly || got.SameSite != http.SameSiteStrictMode {
		t.Fatalf("Cookie falsch: %+v", got)
	}
	res2, err := client.Get(ts.URL + "/?t=falsch")
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != 403 {
		t.Errorf("falscher Schlüssel in der URL: %d, erwartet 403", res2.StatusCode)
	}
}

func TestGuardRefusals(t *testing.T) {
	_, be, ts := newTest(t)
	cases := []struct {
		name   string
		method string
		hdr    map[string]string
		want   int
	}{
		{"ohne Schlüssel", "GET", nil, 403},
		{"falscher Schlüssel", "GET", map[string]string{"Cookie": CookieName + "=nein"}, 403},
		{"falscher Host", "GET", map[string]string{"Cookie": CookieName + "=" + testToken, "Host": "evil.example:80"}, 403},
		{"Host ohne Port", "GET", map[string]string{"Cookie": CookieName + "=" + testToken, "Host": "127.0.0.1"}, 403},
		{"POST ohne Kopf", "POST", map[string]string{"Cookie": CookieName + "=" + testToken}, 403},
		{"POST fremder Origin", "POST", map[string]string{"Cookie": CookieName + "=" + testToken, "X-Seamwalk": "1", "Origin": "http://evil.example"}, 403},
		{"POST mit null-Origin", "POST", map[string]string{"Cookie": CookieName + "=" + testToken, "X-Seamwalk": "1", "Origin": "null"}, 403},
		{"DELETE ohne Kopf", "DELETE", map[string]string{"Cookie": CookieName + "=" + testToken}, 403},
	}
	for _, c := range cases {
		path := "/api/zustand"
		if c.method == "POST" {
			path = "/api/sperren"
		} else if c.method == "DELETE" {
			path = "/api/koppeln/warten"
		}
		if res := do(t, ts, c.method, path, nil, c.hdr); res.StatusCode != c.want {
			t.Errorf("%s: %d, erwartet %d", c.name, res.StatusCode, c.want)
		}
	}
	if n := be.count(); n != 0 {
		t.Errorf("abgewiesene Anfragen erreichten das Backend %d-mal", n)
	}
	// Eigener Origin und der Schlüssel gehen durch.
	h := authed()
	h["Origin"] = ts.URL
	if res := do(t, ts, "POST", "/api/sperren", nil, h); res.StatusCode != 200 {
		t.Errorf("erlaubte Anfrage: %d", res.StatusCode)
	}
}

// Eigenschaft: Ohne gültigen Schlüssel, richtigen Host und (bei Änderungen) Kopf und Origin erreicht keine Anfrage
// das Backend; mit allem erreicht sie es. Zufällige Mischungen über alle Wege.
func TestPropGuardNeverLetsUnauthorisedThrough(t *testing.T) {
	_, be, ts := newTest(t)
	type route struct{ method, path string }
	routes := []route{
		{"GET", "/api/zustand"}, {"GET", "/api/pingen"}, {"POST", "/api/anordnen"}, {"POST", "/api/entkoppeln"}, {"GET", "/api/finden"},
		{"POST", "/api/koppeln/warten"}, {"GET", "/api/koppeln/warten"}, {"DELETE", "/api/koppeln/warten"}, {"POST", "/api/koppeln/beitreten"},
		{"POST", "/api/senden"}, {"GET", "/api/empfangen"}, {"POST", "/api/ordner"}, {"POST", "/api/diktat"}, {"POST", "/api/sperren"},
		{"POST", "/api/kante"}, {"GET", "/api/einstellungen"}, {"PUT", "/api/einstellungen"}, {"POST", "/api/dienst"}, {"GET", "/api/pruefen"},
	}
	rng := rand.New(rand.NewSource(7))
	pick := func(opts ...string) string { return opts[rng.Intn(len(opts))] }
	for i := 0; i < 600; i++ {
		r := routes[rng.Intn(len(routes))]
		hdr := map[string]string{}
		ok := true
		switch pick("gut", "kein", "falsch", "kurz", "lang") {
		case "gut":
			hdr["Cookie"] = CookieName + "=" + testToken
		case "kein":
			ok = false
		case "falsch":
			hdr["Cookie"] = CookieName + "=" + testToken + "x"
			ok = false
		case "kurz":
			hdr["Cookie"] = CookieName + "=" + testToken[:len(testToken)-1]
			ok = false
		case "lang":
			hdr["Cookie"] = CookieName + "=" + strings.Repeat("a", 5000)
			ok = false
		}
		if pick("ja", "nein") == "nein" {
			hdr["Host"] = pick("evil.example", "127.0.0.1", "localhost:1", "127.0.0.1.evil.example:80")
			ok = false
		}
		change := r.method != "GET"
		if change {
			if pick("ja", "nein") == "ja" {
				hdr["X-Seamwalk"] = "1"
			} else {
				ok = false
			}
			switch pick("keiner", "eigener", "fremd") {
			case "eigener":
				hdr["Origin"] = ts.URL
			case "fremd":
				hdr["Origin"] = pick("http://evil.example", "null", "http://127.0.0.1:1")
				ok = false
			}
		}
		before := be.count()
		var body io.Reader
		if change {
			body = strings.NewReader("{}")
			hdr["Content-Type"] = "application/json"
		}
		res := do(t, ts, r.method, r.path, body, hdr)
		reached := be.count() > before
		if !ok && (reached || res.StatusCode != 403) {
			t.Fatalf("Durchbruch: %s %s mit %v → %d, Backend erreicht: %v", r.method, r.path, hdr, res.StatusCode, reached)
		}
		if ok && res.StatusCode == 403 {
			t.Fatalf("erlaubte Anfrage abgewiesen: %s %s mit %v", r.method, r.path, hdr)
		}
	}
}

func TestArrangeErrorsBecomeJSON(t *testing.T) {
	_, be, ts := newTest(t)
	h := authed()
	h["Content-Type"] = "application/json"
	res := do(t, ts, "POST", "/api/anordnen", strings.NewReader(`{"name":"rechner-b","seite":"kaputt"}`), h)
	var e map[string]string
	json.NewDecoder(res.Body).Decode(&e)
	if res.StatusCode != 400 || e["fehler"] != "so nicht" {
		t.Fatalf("erwartet 400 mit Fehlertext, bekam %d %v", res.StatusCode, e)
	}
	if len(be.arranged) != 1 || be.arranged[0] != [2]string{"rechner-b", "kaputt"} {
		t.Fatalf("Backend bekam %v", be.arranged)
	}
	if res := do(t, ts, "POST", "/api/anordnen", strings.NewReader(`{kaputt`), h); res.StatusCode != 400 {
		t.Errorf("unlesbare Anfrage: %d, erwartet 400", res.StatusCode)
	}
}

func multipartBody(t *testing.T, fields [][3]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if f[0] == "datei" {
			fw, _ := w.CreateFormFile("datei", f[1])
			fw.Write([]byte(f[2]))
		} else {
			w.WriteField(f[0], f[2])
		}
	}
	w.Close()
	return &buf, w.FormDataContentType()
}

func TestSendUploadKeepsNameAndCleansUp(t *testing.T) {
	srv, be, ts := newTest(t)
	body, ct := multipartBody(t, [][3]string{{"an", "", "rechner-b"}, {"datei", "hallo welt.txt", "inhalt"}})
	h := authed()
	h["Content-Type"] = ct
	res := do(t, ts, "POST", "/api/senden", body, h)
	var s Sent
	json.NewDecoder(res.Body).Decode(&s)
	if res.StatusCode != 200 || s.File != "hallo welt.txt" || s.Bytes != 6 {
		t.Fatalf("Antwort %d %+v", res.StatusCode, s)
	}
	if len(be.sent) != 1 || be.sent[0] != "hallo welt.txt:inhalt" || be.sentTo != "rechner-b" {
		t.Fatalf("Backend bekam %v an %q", be.sent, be.sentTo)
	}
	if ents, _ := os.ReadDir(srv.tmpDir); len(ents) != 0 {
		t.Errorf("Zwischenordner nicht aufgeräumt: %d Einträge", len(ents))
	}
}

func TestSendRefusesBadForms(t *testing.T) {
	srv, be, ts := newTest(t)
	h := authed()
	// kein Formular
	if res := do(t, ts, "POST", "/api/senden", strings.NewReader("x"), h); res.StatusCode != 400 {
		t.Errorf("ohne Formular: %d", res.StatusCode)
	}
	// Formular ohne Datei
	body, ct := multipartBody(t, [][3]string{{"an", "", "rechner-b"}})
	h["Content-Type"] = ct
	if res := do(t, ts, "POST", "/api/senden", body, h); res.StatusCode != 400 {
		t.Errorf("ohne Datei: %d", res.StatusCode)
	}
	// Name mit Pfad: nur der letzte Teil zählt, nie außerhalb des Zwischenordners
	body, ct = multipartBody(t, [][3]string{{"datei", "../../etc/passwd", "x"}})
	h["Content-Type"] = ct
	res := do(t, ts, "POST", "/api/senden", body, h)
	if res.StatusCode != 200 || len(be.sent) != 1 || !strings.HasPrefix(be.sent[0], "passwd:") {
		t.Errorf("Pfadname: %d %v", res.StatusCode, be.sent)
	}
	// Sendefehler kommt als Fehlertext und räumt auf
	be.sendErr = errors.New("Nachbar nicht erreichbar")
	body, ct = multipartBody(t, [][3]string{{"datei", "a.txt", "x"}})
	h["Content-Type"] = ct
	res = do(t, ts, "POST", "/api/senden", body, h)
	var e map[string]string
	json.NewDecoder(res.Body).Decode(&e)
	if res.StatusCode != 400 || e["fehler"] != "Nachbar nicht erreichbar" {
		t.Errorf("Sendefehler: %d %v", res.StatusCode, e)
	}
	if ents, _ := os.ReadDir(srv.tmpDir); len(ents) != 0 {
		t.Errorf("Zwischenordner nicht aufgeräumt: %d Einträge", len(ents))
	}
}

func TestSettingsRoundTripAndValidation(t *testing.T) {
	_, be, ts := newTest(t)
	h := authed()
	h["Content-Type"] = "application/json"
	res := do(t, ts, "GET", "/api/einstellungen", nil, authed())
	var c config.Config
	json.NewDecoder(res.Body).Decode(&c)
	if c.Name != "rechner-a" || c.Edge != config.EdgeSeamless {
		t.Fatalf("Einstellungen: %+v", c)
	}
	c.Edge = config.EdgeHold
	b, _ := json.Marshal(c)
	if res := do(t, ts, "PUT", "/api/einstellungen", bytes.NewReader(b), h); res.StatusCode != 200 || be.cfg.Edge != config.EdgeHold {
		t.Errorf("Speichern: %d, gespeichert %q", res.StatusCode, be.cfg.Edge)
	}
	c.Edge = "quatsch"
	b, _ = json.Marshal(c)
	if res := do(t, ts, "PUT", "/api/einstellungen", bytes.NewReader(b), h); res.StatusCode != 400 {
		t.Errorf("ungültiger Wert: %d, erwartet 400", res.StatusCode)
	}
}

func TestEventsStreamStateAndCountClients(t *testing.T) {
	srv, be, ts := newTest(t)
	req, _ := http.NewRequest("GET", ts.URL+"/api/ereignisse", nil)
	req.Header.Set("Cookie", CookieName+"="+testToken)
	ctx, cancel := context.WithCancel(context.Background())
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Inhaltsart %q", ct)
	}
	read := func() State {
		buf := make([]byte, 0, 4096)
		one := make([]byte, 1)
		deadline := time.After(3 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatalf("keine Zeile, bisher %q", buf)
			default:
			}
			if _, err := res.Body.Read(one); err != nil {
				t.Fatal(err)
			}
			buf = append(buf, one[0])
			if i := bytes.Index(buf, []byte("data: ")); i >= 0 && bytes.HasSuffix(buf, []byte("\n\n")) {
				var st State
				if err := json.Unmarshal(buf[i+6:bytes.LastIndex(buf, []byte("\n\n"))], &st); err != nil {
					t.Fatal(err)
				}
				return st
			}
		}
	}
	if st := read(); st.Active != "rechner-b" {
		t.Fatalf("erster Zustand: %+v", st)
	}
	be.follow <- State{Running: true, Name: "rechner-a", Active: "rechner-a"}
	if st := read(); st.Active != "rechner-a" {
		t.Fatalf("zweiter Zustand: %+v", st)
	}
	if srv.Clients() != 1 {
		t.Errorf("Verbindungen: %d, erwartet 1", srv.Clients())
	}
	cancel()
	for i := 0; i < 50 && srv.Clients() != 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.Clients() != 0 {
		t.Errorf("nach dem Trennen noch %d Verbindungen", srv.Clients())
	}
	if time.Since(srv.LastSeen()) > 2*time.Second {
		t.Errorf("LastSeen nicht gesetzt")
	}
}

func TestURLAndToken(t *testing.T) {
	a, _ := NewToken()
	b, _ := NewToken()
	if len(a) != 48 || a == b {
		t.Errorf("Schlüssel: %q %q", a, b)
	}
	if u := URL("127.0.0.1:99", "a b"); u != "http://127.0.0.1:99/?t=a+b" {
		t.Errorf("URL %q", u)
	}
}

// „Code zeigen“ reicht den Schalter Ersetzen an das Backend weiter; ohne Inhalt bleibt er aus.
func TestPairWaitPassesReplace(t *testing.T) {
	_, be, ts := newTest(t)
	h := authed()
	h["Content-Type"] = "application/json"
	res := do(t, ts, "POST", "/api/koppeln/warten", strings.NewReader(`{"ersetzen":true}`), h)
	var v PairView
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil || res.StatusCode != 200 {
		t.Fatalf("Antwort %d: %v", res.StatusCode, err)
	}
	be.mu.Lock()
	got := be.waitReplace
	be.mu.Unlock()
	if !got || !v.Replace {
		t.Fatalf("Ersetzen kam nicht an: Backend %v, Antwort %v", got, v.Replace)
	}
	if res := do(t, ts, "POST", "/api/koppeln/warten", nil, authed()); res.StatusCode != 200 {
		t.Fatalf("ohne Inhalt: %d", res.StatusCode)
	}
	be.mu.Lock()
	got = be.waitReplace
	be.mu.Unlock()
	if got {
		t.Fatal("ohne Inhalt wurde ersetzt")
	}
	if res := do(t, ts, "POST", "/api/koppeln/warten", strings.NewReader("kaputt"), h); res.StatusCode != 400 {
		t.Fatalf("unlesbarer Inhalt: %d, erwartet 400", res.StatusCode)
	}
}
