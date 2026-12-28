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
	"github.com/datlippi/seamwalk/internal/mesh"
)

// fake is a backend that counts every call.
type fake struct {
	asked    int // calls of AskMouse
	mu       sync.Mutex
	calls    int
	arranged [][2]string
	sent     []string // name:content
	sentTo   string
	sendErr  error
	cfg      config.Config
	edge     string
	follow   chan State

	waitReplace bool // last "replace" setting when showing the code
	findErr     error
}

func (f *fake) hit() { f.mu.Lock(); f.calls++; f.mu.Unlock() }
func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fake) State(context.Context) State {
	f.hit()
	return State{Running: true, Name: "machine-a", Neighbors: []Neighbor{}}
}
func (f *fake) Follow(ctx context.Context, emit func(State)) {
	f.hit()
	emit(State{Running: true, Name: "machine-a", Active: "machine-b"})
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
	return map[string]float64{"machine-b": 1.5}
}
func (f *fake) Arrange(_ context.Context, name, side, _ string) (string, error) {
	f.hit()
	f.arranged = append(f.arranged, [2]string{name, side})
	if side == "broken" {
		return "", errors.New("not like that")
	}
	return "", nil
}
func (f *fake) Unpair(context.Context, string) (Unpaired, error) {
	f.hit()
	return Unpaired{Told: true}, nil
}
func (f *fake) Find(context.Context) ([]Found, error) { f.hit(); return nil, f.findErr }
func (f *fake) PairWaitStart(_ context.Context, replace bool) (PairView, error) {
	f.waitReplace = replace
	f.hit()
	return PairView{State: "waiting", Code: "123456"}, nil
}
func (f *fake) PairWaitView() PairView { f.hit(); return PairView{} }
func (f *fake) PairWaitCancel()        { f.hit() }
func (f *fake) PairJoin(context.Context, JoinReq) (Joined, error) {
	f.hit()
	return Joined{Peer: "machine-b", Side: "left"}, nil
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
	return Sent{File: name, To: "machine-b", Bytes: int64(len(b))}, nil
}
func (f *fake) Received() ([]Received, error)                    { f.hit(); return nil, nil }
func (f *fake) OpenFolder() error                                { f.hit(); return nil }
func (f *fake) ToggleDictation(context.Context) (string, error)  { f.hit(); return "ok", nil }
func (f *fake) Lock(context.Context) ([]string, []string, error) { f.hit(); return nil, nil, nil }
func (f *fake) AskMouse(context.Context) error                   { f.hit(); f.asked++; return nil }
func (f *fake) SetEdge(_ context.Context, w string) error        { f.hit(); f.edge = w; return nil }
func (f *fake) SetPeerEdge(_ context.Context, n, w string) error {
	f.hit()
	f.edge = n + ":" + w
	return nil
}
func (f *fake) ApplyLayout(_ context.Context, pos map[string]mesh.Pos, _ []string) (LayoutResult, error) {
	f.hit()
	if _, ok := pos["machine-x"]; ok {
		return LayoutResult{}, errors.New("\"machine-x\" is not on the map")
	}
	return LayoutResult{Done: []string{"ok"}}, nil
}
func (f *fake) Settings() (config.Config, error)      { f.hit(); return f.cfg, nil }
func (f *fake) SaveSettings(c config.Config) error    { f.hit(); f.cfg = c; return c.Validate() }
func (f *fake) Service(context.Context, string) error { f.hit(); return nil }
func (f *fake) Check(context.Context) ([]CheckLine, error) {
	f.hit()
	return []CheckLine{{Kind: "ok", Text: "x"}}, nil
}

const (
	testToken   = "secret-key"
	testSession = "5e55105e55105e55105e5510"
)

func newTest(t *testing.T) (*Server, *fake, *httptest.Server) {
	t.Helper()
	be := &fake{cfg: config.Default("machine-a"), follow: make(chan State, 4)}
	ts := httptest.NewUnstartedServer(nil)
	addr := ts.Listener.Addr().String()
	srv := New(be, testToken, addr, t.TempDir())
	srv.sessions = append(srv.sessions, testSession) // as after redeeming a ticket
	ts.Config.Handler = srv.Handler()
	ts.Start()
	t.Cleanup(ts.Close)
	return srv, be, ts
}

// do sends a request with headers of free choice.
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

// authed are the headers of an allowed, changing request.
func authed() map[string]string {
	return map[string]string{SessionHeader: testSession, "X-Seamwalk": "1"}
}

func TestStaticAssetsServed(t *testing.T) {
	_, _, ts := newTest(t)
	for path, want := range map[string]string{"/": "<title>seamwalk</title>", "/app.js": "api('GET'", "/app.css": "--accent", "/icon.svg": "<svg"} {
		res := do(t, ts, "GET", path, nil, authed())
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !strings.Contains(string(b), want) {
			t.Errorf("%s: %d, does not contain %q", path, res.StatusCode, want)
		}
	}
	if res := do(t, ts, "GET", "/does-not-exist", nil, authed()); res.StatusCode != 404 {
		t.Errorf("unknown path: %d, want 404", res.StatusCode)
	}
}

// O355: a ticket counts once and is traded for a session key in the fragment; there is no cookie the browser could
// send to other ports on 127.0.0.1. The permanent key opens neither the page nor the API.
func TestTicketOnceForSessionWithoutCookie(t *testing.T) {
	srv, be, ts := newTest(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) *http.Response {
		res, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	ticket, _ := srv.Ticket()
	res := get("/?t=" + ticket)
	loc := res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/#s=") {
		t.Fatalf("want a redirect to /#s=…, got %d %q", res.StatusCode, loc)
	}
	if len(res.Cookies()) != 0 || res.Header.Get("Set-Cookie") != "" {
		t.Fatalf("cookie set: %v", res.Cookies())
	}
	session := strings.TrimPrefix(loc, "/#s=")
	if session == ticket || session == testToken {
		t.Fatal("session equals ticket or permanent key")
	}
	if r := do(t, ts, "GET", "/api/state", nil, map[string]string{SessionHeader: session}); r.StatusCode != 200 {
		t.Fatalf("session from the ticket does not count: %d", r.StatusCode)
	}
	if r := get("/?t=" + ticket); r.StatusCode != 403 {
		t.Errorf("ticket redeemed twice: %d", r.StatusCode)
	}
	if r := get("/?t=" + testToken); r.StatusCode != 403 {
		t.Errorf("permanent key in the URL accepted: %d", r.StatusCode)
	}
	before := be.count()
	for _, hdr := range []map[string]string{
		{"Cookie": "seamwalk=" + testToken},
		{"Cookie": "seamwalk=" + session},
		{SessionHeader: testToken},
		{SessionHeader: ticket},
	} {
		if r := do(t, ts, "GET", "/api/state", nil, hdr); r.StatusCode != 403 {
			t.Errorf("%v: %d, want 403", hdr, r.StatusCode)
		}
	}
	if be.count() != before {
		t.Error("refused requests reached the backend")
	}
	// Expired does not count.
	old, _ := srv.Ticket()
	srv.authMu.Lock()
	srv.tickets[old] = time.Now().Add(-time.Second)
	srv.authMu.Unlock()
	if r := get("/?t=" + old); r.StatusCode != 403 {
		t.Errorf("expired ticket: %d", r.StatusCode)
	}
}

// A new ticket comes only for a proof over a fresh nonce (HMAC with the permanent key); the key itself is not
// accepted. In turn the answer proves that the server knows the key.
func TestTicketNeedsProofAndServerProvesKey(t *testing.T) {
	_, _, ts := newTest(t)
	nonce := strings.Repeat("ab", 32)
	other := strings.Repeat("cd", 32)
	cases := []struct {
		name string
		hdr  map[string]string
		want int
	}{
		{"nothing", nil, 403},
		{"permanent key in a header", map[string]string{"X-Seamwalk-Key": testToken}, 403},
		{"permanent key as proof", map[string]string{NonceHeader: nonce, ProofHeader: testToken}, 403},
		{"proof without nonce", map[string]string{ProofHeader: TicketProof(testToken, nonce)}, 403},
		{"proof for another nonce", map[string]string{NonceHeader: other, ProofHeader: TicketProof(testToken, nonce)}, 403},
		{"proof with wrong key", map[string]string{NonceHeader: nonce, ProofHeader: TicketProof("wrong", nonce)}, 403},
		{"server proof as proof", map[string]string{NonceHeader: nonce, ProofHeader: ServerProof(testToken, nonce)}, 403},
		{"nonce too short", map[string]string{NonceHeader: "ab", ProofHeader: TicketProof(testToken, "ab")}, 403},
		{"nonce not hex", map[string]string{NonceHeader: strings.Repeat("zz", 32), ProofHeader: TicketProof(testToken, strings.Repeat("zz", 32))}, 403},
		{"right", map[string]string{NonceHeader: nonce, ProofHeader: TicketProof(testToken, nonce)}, 200},
	}
	for _, c := range cases {
		r := do(t, ts, "POST", "/api/ticket", nil, c.hdr)
		if r.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.name, r.StatusCode, c.want)
			continue
		}
		if c.want != 200 {
			continue
		}
		var out struct{ Ticket, Proof string }
		json.NewDecoder(r.Body).Decode(&out)
		if out.Ticket == "" || out.Proof != ServerProof(testToken, nonce) {
			t.Errorf("answer without ticket or without matching server proof: %+v", out)
		}
	}
	if TicketProof(testToken, nonce) == ServerProof(testToken, nonce) {
		t.Error("proof and server proof are equal: a foreign server could return the proof as its own")
	}
}

// The events also take the key as ?s= (EventSource sets no headers), other paths do not.
func TestSessionInQueryOnlyForEvents(t *testing.T) {
	_, _, ts := newTest(t)
	if r := do(t, ts, "GET", "/api/state?s="+testSession, nil, nil); r.StatusCode != 403 {
		t.Errorf("?s= accepted for state: %d", r.StatusCode)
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
		{"without key", "GET", nil, 403},
		{"wrong key", "GET", map[string]string{SessionHeader: "no"}, 403},
		{"wrong host", "GET", map[string]string{SessionHeader: testSession, "Host": "evil.example:80"}, 403},
		{"host without port", "GET", map[string]string{SessionHeader: testSession, "Host": "127.0.0.1"}, 403},
		{"POST without header", "POST", map[string]string{SessionHeader: testSession}, 403},
		{"POST foreign origin", "POST", map[string]string{SessionHeader: testSession, "X-Seamwalk": "1", "Origin": "http://evil.example"}, 403},
		{"POST with null origin", "POST", map[string]string{SessionHeader: testSession, "X-Seamwalk": "1", "Origin": "null"}, 403},
		{"DELETE without header", "DELETE", map[string]string{SessionHeader: testSession}, 403},
	}
	for _, c := range cases {
		path := "/api/state"
		if c.method == "POST" {
			path = "/api/lock"
		} else if c.method == "DELETE" {
			path = "/api/pair/wait"
		}
		if res := do(t, ts, c.method, path, nil, c.hdr); res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.name, res.StatusCode, c.want)
		}
	}
	if n := be.count(); n != 0 {
		t.Errorf("refused requests reached the backend %d times", n)
	}
	// Own origin and the key get through.
	h := authed()
	h["Origin"] = ts.URL
	if res := do(t, ts, "POST", "/api/lock", nil, h); res.StatusCode != 200 {
		t.Errorf("allowed request: %d", res.StatusCode)
	}
}

// Property: without a valid key, the right host and (for changes) header and origin no request reaches the backend;
// with all of them it does. Random mixes over all routes.
func TestPropGuardNeverLetsUnauthorizedThrough(t *testing.T) {
	_, be, ts := newTest(t)
	type route struct{ method, path string }
	routes := []route{
		{"GET", "/api/state"}, {"GET", "/api/ping"}, {"POST", "/api/arrange"}, {"POST", "/api/map"}, {"POST", "/api/unpair"}, {"GET", "/api/find"},
		{"POST", "/api/pair/wait"}, {"GET", "/api/pair/wait"}, {"DELETE", "/api/pair/wait"}, {"POST", "/api/pair/join"},
		{"POST", "/api/send"}, {"GET", "/api/received"}, {"POST", "/api/folder"}, {"POST", "/api/dictation"}, {"POST", "/api/lock"}, {"POST", "/api/mouse"},
		{"POST", "/api/edge"}, {"GET", "/api/settings"}, {"PUT", "/api/settings"}, {"POST", "/api/service"}, {"GET", "/api/check"},
	}
	rng := rand.New(rand.NewSource(7))
	pick := func(opts ...string) string { return opts[rng.Intn(len(opts))] }
	for i := 0; i < 600; i++ {
		r := routes[rng.Intn(len(routes))]
		hdr := map[string]string{}
		ok := true
		switch pick("good", "none", "wrong", "short", "long") {
		case "good":
			hdr[SessionHeader] = testSession
		case "none":
			ok = false
		case "wrong":
			hdr[SessionHeader] = testSession + "x"
			ok = false
		case "short":
			hdr[SessionHeader] = testSession[:len(testSession)-1]
			ok = false
		case "long":
			hdr[SessionHeader] = strings.Repeat("a", 5000)
			ok = false
		}
		if pick("yes", "no") == "no" {
			hdr["Host"] = pick("evil.example", "127.0.0.1", "localhost:1", "127.0.0.1.evil.example:80")
			ok = false
		}
		change := r.method != "GET"
		if change {
			if pick("yes", "no") == "yes" {
				hdr["X-Seamwalk"] = "1"
			} else {
				ok = false
			}
			switch pick("none", "own", "foreign") {
			case "own":
				hdr["Origin"] = ts.URL
			case "foreign":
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
			t.Fatalf("breakthrough: %s %s with %v → %d, backend reached: %v", r.method, r.path, hdr, res.StatusCode, reached)
		}
		if ok && res.StatusCode == 403 {
			t.Fatalf("allowed request refused: %s %s with %v", r.method, r.path, hdr)
		}
	}
}

func TestArrangeErrorsBecomeJSON(t *testing.T) {
	_, be, ts := newTest(t)
	h := authed()
	h["Content-Type"] = "application/json"
	res := do(t, ts, "POST", "/api/arrange", strings.NewReader(`{"name":"machine-b","side":"broken"}`), h)
	var e map[string]string
	json.NewDecoder(res.Body).Decode(&e)
	if res.StatusCode != 400 || e["error"] != "not like that" {
		t.Fatalf("want 400 with error text, got %d %v", res.StatusCode, e)
	}
	if len(be.arranged) != 1 || be.arranged[0] != [2]string{"machine-b", "broken"} {
		t.Fatalf("backend got %v", be.arranged)
	}
	if res := do(t, ts, "POST", "/api/arrange", strings.NewReader(`{broken`), h); res.StatusCode != 400 {
		t.Errorf("unreadable request: %d, want 400", res.StatusCode)
	}
}

func multipartBody(t *testing.T, fields [][3]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if f[0] == "file" {
			fw, _ := w.CreateFormFile("file", f[1])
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
	body, ct := multipartBody(t, [][3]string{{"to", "", "machine-b"}, {"file", "hello world.txt", "content"}})
	h := authed()
	h["Content-Type"] = ct
	res := do(t, ts, "POST", "/api/send", body, h)
	var s Sent
	json.NewDecoder(res.Body).Decode(&s)
	if res.StatusCode != 200 || s.File != "hello world.txt" || s.Bytes != 7 {
		t.Fatalf("answer %d %+v", res.StatusCode, s)
	}
	if len(be.sent) != 1 || be.sent[0] != "hello world.txt:content" || be.sentTo != "machine-b" {
		t.Fatalf("backend got %v to %q", be.sent, be.sentTo)
	}
	if ents, _ := os.ReadDir(srv.tmpDir); len(ents) != 0 {
		t.Errorf("upload folder not cleaned up: %d entries", len(ents))
	}
}

func TestSendRefusesBadForms(t *testing.T) {
	srv, be, ts := newTest(t)
	h := authed()
	// no form
	if res := do(t, ts, "POST", "/api/send", strings.NewReader("x"), h); res.StatusCode != 400 {
		t.Errorf("without form: %d", res.StatusCode)
	}
	// form without file
	body, ct := multipartBody(t, [][3]string{{"to", "", "machine-b"}})
	h["Content-Type"] = ct
	if res := do(t, ts, "POST", "/api/send", body, h); res.StatusCode != 400 {
		t.Errorf("without file: %d", res.StatusCode)
	}
	// name with a path: only the last part counts, never outside the upload folder
	body, ct = multipartBody(t, [][3]string{{"file", "../../etc/passwd", "x"}})
	h["Content-Type"] = ct
	res := do(t, ts, "POST", "/api/send", body, h)
	if res.StatusCode != 200 || len(be.sent) != 1 || !strings.HasPrefix(be.sent[0], "passwd:") {
		t.Errorf("path name: %d %v", res.StatusCode, be.sent)
	}
	// a send error comes as error text and cleans up
	be.sendErr = errors.New("neighbor unreachable")
	body, ct = multipartBody(t, [][3]string{{"file", "a.txt", "x"}})
	h["Content-Type"] = ct
	res = do(t, ts, "POST", "/api/send", body, h)
	var e map[string]string
	json.NewDecoder(res.Body).Decode(&e)
	if res.StatusCode != 400 || e["error"] != "neighbor unreachable" {
		t.Errorf("send error: %d %v", res.StatusCode, e)
	}
	if ents, _ := os.ReadDir(srv.tmpDir); len(ents) != 0 {
		t.Errorf("upload folder not cleaned up: %d entries", len(ents))
	}
}

func TestSettingsRoundTripAndValidation(t *testing.T) {
	_, be, ts := newTest(t)
	h := authed()
	h["Content-Type"] = "application/json"
	res := do(t, ts, "GET", "/api/settings", nil, authed())
	var c config.Config
	json.NewDecoder(res.Body).Decode(&c)
	if c.Name != "machine-a" || c.Edge != config.EdgeSeamless {
		t.Fatalf("settings: %+v", c)
	}
	c.Edge = config.EdgeHold
	b, _ := json.Marshal(c)
	if res := do(t, ts, "PUT", "/api/settings", bytes.NewReader(b), h); res.StatusCode != 200 || be.cfg.Edge != config.EdgeHold {
		t.Errorf("save: %d, saved %q", res.StatusCode, be.cfg.Edge)
	}
	c.Edge = "nonsense"
	b, _ = json.Marshal(c)
	if res := do(t, ts, "PUT", "/api/settings", bytes.NewReader(b), h); res.StatusCode != 400 {
		t.Errorf("invalid value: %d, want 400", res.StatusCode)
	}
}

func TestEventsStreamStateAndCountClients(t *testing.T) {
	srv, be, ts := newTest(t)
	req, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set(SessionHeader, testSession)
	ctx, cancel := context.WithCancel(context.Background())
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	read := func() State {
		buf := make([]byte, 0, 4096)
		one := make([]byte, 1)
		deadline := time.After(3 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatalf("no line, so far %q", buf)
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
	if st := read(); st.Active != "machine-b" {
		t.Fatalf("first state: %+v", st)
	}
	be.follow <- State{Running: true, Name: "machine-a", Active: "machine-a"}
	if st := read(); st.Active != "machine-a" {
		t.Fatalf("second state: %+v", st)
	}
	if srv.Clients() != 1 {
		t.Errorf("connections: %d, want 1", srv.Clients())
	}
	cancel()
	for i := 0; i < 50 && srv.Clients() != 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.Clients() != 0 {
		t.Errorf("still %d connections after disconnecting", srv.Clients())
	}
	if time.Since(srv.LastSeen()) > 2*time.Second {
		t.Errorf("LastSeen not set")
	}
}

func TestURLAndToken(t *testing.T) {
	a, _ := NewToken()
	b, _ := NewToken()
	if len(a) != 48 || a == b {
		t.Errorf("keys: %q %q", a, b)
	}
	if u := URL("127.0.0.1:99", "a b"); u != "http://127.0.0.1:99/?t=a+b" {
		t.Errorf("URL %q", u)
	}
}

// O422: "Show code" can replace a newly installed machine of the same name; without a body it stays off.
func TestPairWaitPassesReplace(t *testing.T) {
	_, be, ts := newTest(t)
	h := authed()
	h["Content-Type"] = "application/json"
	if r := do(t, ts, "POST", "/api/pair/wait", strings.NewReader(`{"replace":true}`), h); r.StatusCode != 200 || !be.waitReplace {
		t.Fatalf("with replace: %d, replace=%v", r.StatusCode, be.waitReplace)
	}
	if r := do(t, ts, "POST", "/api/pair/wait", nil, authed()); r.StatusCode != 200 || be.waitReplace {
		t.Fatalf("without body: %d, replace=%v", r.StatusCode, be.waitReplace)
	}
}

// If searching the network does not work here (without avahi, say), that is not an error of the interface: 200 with
// "error", so the browser console does not show a 500 on every visit to "Pair".
func TestFindFailureIsNoServerError(t *testing.T) {
	_, be, ts := newTest(t)
	be.findErr = errors.New("avahi-browse missing")
	res := do(t, ts, "GET", "/api/find", nil, authed())
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(b), `"error":"avahi-browse missing"`) {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
}

func TestAskMouse(t *testing.T) {
	_, be, ts := newTest(t)
	if res := do(t, ts, "POST", "/api/mouse", strings.NewReader("{}"), authed()); res.StatusCode != 200 || be.asked != 1 {
		t.Errorf("status %d, asked %d times", res.StatusCode, be.asked)
	}
}
