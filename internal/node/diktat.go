// Diktat: Aufnahme, Mikrofon verleihen, Transkription (eine zur Zeit, kurze Warteschlange mit einem Platz je Nachbar),
// Einfügen. Jedes Transkript, ob fern oder lokal, wird vor dem Tippen gesäubert (typedText); kann das Werkzeug es nicht
// tippen (ydotool und Umlaute), landet es in der Zwischenablage.

package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/ui"
)

// ---- Diktat ----

// micNode liefert, auf welchem Rechner aufgenommen wird ("" = hier).
// „platz“ heißt: auf dem Platz-Rechner, und als solcher gilt nur, wer sich so meldet und diesen Rechner gerade
// steuert (laufender Besuch von ihm). Die Angabe im Ping allein genügt nicht, sonst holte sich jeder Nachbar das
// Diktat, der sie behauptet; der Besucher dagegen tippt hier ohnehin. Ohne solchen Besuch wird hier aufgenommen.
func (n *Node) micNode() string {
	switch m := n.cfg.Dictation.Mic; m {
	case "", config.MicTarget, n.cfg.Name:
		return ""
	case config.MicSeat:
		if n.cfg.Seat {
			return ""
		}
		n.mu.Lock()
		from := n.visPrev.ReceivingFrom
		n.mu.Unlock()
		if p, ok := n.store.Get(from); ok && from != "" && p.Seat {
			return from
		}
		return ""
	default:
		return m
	}
}

// DictationResult ist, was ein Umschalten bewirkt hat.
type DictationResult struct {
	Phase    string `json:"phase"`
	Text     string `json:"text,omitempty"`
	Mic      string `json:"mikro"`
	Server   string `json:"server,omitempty"`
	Fallback bool   `json:"rueckfall,omitempty"`
	Note     string `json:"hinweis,omitempty"`
	// Clipboard: Der Text wurde nicht getippt, sondern liegt in der Zwischenablage (das Werkzeug konnte ihn nicht tippen).
	Clipboard bool `json:"zwischenablage,omitempty"`
}

// ToggleDictation startet die Aufnahme oder beendet sie, lässt transkribieren und fügt den Text hier ein.
func (n *Node) ToggleDictation(ctx context.Context) (DictationResult, error) {
	n.mu.Lock()
	phase := n.dict.phase
	n.mu.Unlock()
	switch phase {
	case DictReady:
		return n.startDictation(ctx)
	case DictRecording:
		return n.finishDictation(ctx)
	default:
		return DictationResult{Phase: phase}, errors.New("Diktat wird gerade transkribiert – kurz warten")
	}
}

func (n *Node) startDictation(ctx context.Context) (DictationResult, error) {
	// Ohne Transkriptions-Rechner und ohne eigenes Backend wäre die Aufnahme umsonst: gar nicht erst anfangen.
	if srv := n.cfg.Dictation.Server; n.backend == nil && (srv == "" || srv == n.cfg.Name) {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("kein Diktat-Backend")
		}
		return DictationResult{Phase: DictReady}, fmt.Errorf("Diktat nicht möglich, die Aufnahme wurde gar nicht erst gestartet: %v", reason)
	}
	mic := n.micNode()
	res := DictationResult{Phase: DictRecording, Mic: n.cfg.Name}
	n.mu.Lock()
	defer n.publish()
	defer n.mu.Unlock()
	if mic == "" {
		if n.desk == nil || n.desk.Recorder == nil {
			return res, errors.New("kein Aufnahme-Programm (pw-record oder parecord)")
		}
		path := filepath.Join(n.tmp, fmt.Sprintf("seamwalk-diktat-%d.wav", time.Now().UnixNano()))
		stop, err := n.desk.Recorder.Start(ctx, path)
		if err != nil {
			return res, fmt.Errorf("Aufnahme starten: %w", err)
		}
		stop = n.limitRecording(stop)
		n.dict = dictState{phase: DictRecording, stopSelf: stop, path: path}
		return res, nil
	}
	p, ok := n.store.Get(mic)
	if !ok {
		return res, fmt.Errorf("Mikro-Rechner %q ist nicht gekoppelt", mic)
	}
	n.mu.Unlock()
	_, _, err := n.client.Call(ctx, p, "aufnahme", map[string]string{"aktion": "start"}, nil, 0, 1<<10)
	n.mu.Lock()
	if err != nil {
		return res, fmt.Errorf("Aufnahme auf %s: %w", mic, err)
	}
	n.dict = dictState{phase: DictRecording, micNode: mic}
	res.Mic = mic
	return res, nil
}

// limitRecording beendet eine Aufnahme nach dictation.MaxRecording von selbst, damit ein vergessenes Diktat nicht
// über die Grenze des Transkriptions-Rechners wächst. stop darf danach beliebig oft aufgerufen werden.
func (n *Node) limitRecording(stop func() error) func() error {
	var once sync.Once
	var err error
	run := func() error {
		once.Do(func() { err = stop() })
		return err
	}
	limit := n.maxRecord
	if limit <= 0 {
		limit = dictation.MaxRecording
	}
	time.AfterFunc(limit, func() {
		first := false
		once.Do(func() { first = true; err = stop() })
		if first {
			n.log.Printf("Aufnahme nach %s beendet – beim nächsten Druck wird transkribiert", limit.Round(time.Second))
			if n.desk != nil {
				n.desk.Notify("Aufnahme beendet", "Zehn Minuten sind voll – der nächste Druck transkribiert, was bis jetzt aufgenommen ist.")
			}
		}
	})
	return run
}

func (n *Node) finishDictation(ctx context.Context) (DictationResult, error) {
	n.mu.Lock()
	st := n.dict
	n.dict.phase = DictTranscribing
	n.mu.Unlock()
	n.publish()
	defer func() {
		n.mu.Lock()
		n.dict = dictState{phase: DictReady}
		n.mu.Unlock()
		n.publish()
	}()
	res := DictationResult{Phase: DictReady, Mic: n.cfg.Name}
	var wav []byte
	if st.micNode == "" {
		err := st.stopSelf()
		if err == nil {
			wav, err = os.ReadFile(st.path)
		}
		os.Remove(st.path)
		if err != nil {
			return res, fmt.Errorf("Aufnahme beenden: %w", err)
		}
	} else {
		res.Mic = st.micNode
		p, ok := n.store.Get(st.micNode)
		if !ok {
			return res, fmt.Errorf("Mikro-Rechner %q nicht mehr gekoppelt", st.micNode)
		}
		var err error
		_, wav, err = n.client.Call(ctx, p, "aufnahme", map[string]string{"aktion": "stopp"}, nil, 0, dictation.MaxWAV)
		if err != nil {
			return res, fmt.Errorf("Aufnahme von %s holen: %w", st.micNode, err)
		}
	}
	text, server, fallback, err := n.transcribe(ctx, wav)
	text = typedText(text) // auch lokal: Das eigene Backend hört womöglich die Aufnahme eines Nachbarn
	res.Server, res.Fallback = server, fallback != nil
	if err != nil {
		if n.desk != nil {
			n.desk.Notify("Diktat fehlgeschlagen", err.Error())
		}
		return res, err
	}
	res.Text = text
	if fallback != nil {
		res.Note = fallbackNote(fallback)
		if n.desk != nil {
			n.desk.Notify("Diktat", res.Note)
		}
	}
	if text == "" {
		res.Note = "nichts verstanden"
		return res, nil
	}
	if n.desk == nil || n.desk.Typer == nil {
		return res, errors.New("kein Programm zum Einfügen (wtype, ydotool oder xdotool)")
	}
	err = n.desk.Typer.Type(ctx, text)
	if errors.Is(err, desktop.ErrNotTypable) && n.desk.Clipboard != nil {
		if cerr := n.desk.Clipboard.Write(ctx, desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte(text)}); cerr != nil {
			return res, fmt.Errorf("einfügen: %w; in die Zwischenablage ging es auch nicht: %v", err, cerr)
		}
		res.Clipboard = true
		res.Note = joinNote(res.Note, err.Error()+" – der Text liegt in der Zwischenablage, mit Strg+V einfügen")
		n.desk.Notify("Diktat", res.Note)
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("einfügen: %w", err)
	}
	return res, nil
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// transcribe schickt die Aufnahme an den Transkriptions-Rechner; ist er weg oder lehnt ab, nimmt es das eigene
// Backend. fallback ist dann der Grund, warum es nicht der Transkriptions-Rechner war, sonst nil.
func (n *Node) transcribe(ctx context.Context, wav []byte) (text, server string, fallback, err error) {
	srv := n.cfg.Dictation.Server
	if srv != "" && srv != n.cfg.Name {
		p, ok := n.store.Get(srv)
		if ok {
			_, out, cerr := n.client.Call(ctx, p, "transkribieren", nil, strings.NewReader(string(wav)), int64(len(wav)), 1<<20)
			if cerr == nil {
				return string(out), srv, nil, nil
			}
			n.log.Printf("Transkription auf %s: %v", srv, cerr)
			fallback = cerr
		} else {
			fallback = fmt.Errorf("Transkriptions-Rechner %q ist nicht gekoppelt", srv)
		}
	}
	if n.backend == nil {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("kein Backend")
		}
		if fallback != nil {
			return "", srv, fallback, fmt.Errorf("%v; lokal geht es auch nicht: %v", fallback, reason)
		}
		return "", "", nil, fmt.Errorf("Diktat: %v", reason)
	}
	t, lerr := n.transcribeLocal(ctx, wav)
	return t, n.cfg.Name, fallback, lerr
}

// fallbackNote sagt, warum lokal transkribiert wurde: Ein Transkriptions-Rechner, der geantwortet und abgelehnt hat
// (etwa mit voller Warteschlange), heißt nicht „nicht erreichbar“.
func fallbackNote(why error) string {
	var re *channel.RemoteError
	if errors.As(why, &re) {
		return fmt.Sprintf("Transkriptions-Rechner %s hat abgelehnt (%s) – lokal transkribiert", re.Peer, ui.Clean(re.Msg))
	}
	return "Transkriptions-Rechner nicht erreichbar – lokal transkribiert"
}

// TranscribeQueue ist die Zahl der Transkriptionen von Nachbarn, die hinter der laufenden warten dürfen (je Nachbar
// eine); jede weitere wird sofort abgelehnt. Eine Transkription belegt den Rechner (whisper.cpp lädt das Modell je Aufruf),
// darum läuft immer nur eine.
const TranscribeQueue = 2

// transcribeLocal transkribiert mit dem eigenen Backend. Es läuft immer nur eine Transkription; die nächste wartet,
// bis sie fertig ist oder ctx endet.
func (n *Node) transcribeLocal(ctx context.Context, wav []byte) (string, error) {
	if err := ctx.Err(); err != nil { // select wählt sonst zufällig, auch wenn ctx schon zu Ende ist
		return "", fmt.Errorf("Transkription abgebrochen, bevor sie dran war: %w", err)
	}
	select {
	case n.transcribeRun <- struct{}{}:
	case <-ctx.Done():
		return "", fmt.Errorf("Transkription abgebrochen, bevor sie dran war: %w", ctx.Err())
	}
	defer func() { <-n.transcribeRun }()
	f, err := os.CreateTemp(n.tmp, "seamwalk-transkript-*.wav")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(wav); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	return n.backend.Transcribe(ctx, f.Name())
}

// takeTranscribeSlot nimmt für den Nachbarn from einen der 1+TranscribeQueue Plätze, ohne zu warten. Jeder Nachbar
// hält höchstens einen Platz (eine Anfrage zur Zeit), so teilen sich die Nachbarn die Warteschlange und keiner
// belegt sie allein. release gibt den Platz frei.
func (n *Node) takeTranscribeSlot(from string) (release func(), err error) {
	n.transcribeMu.Lock()
	defer n.transcribeMu.Unlock()
	if n.transcribeBy[from] {
		return nil, fmt.Errorf("für %s wartet oder läuft auf %s schon eine Transkription – erst die fertig werden lassen", from, n.cfg.Name)
	}
	select {
	case n.transcribeIn <- struct{}{}:
	default:
		return nil, fmt.Errorf("Warteschlange für Transkriptionen auf %s ist voll (%d Plätze belegt) – gleich noch einmal versuchen", n.cfg.Name, 1+TranscribeQueue)
	}
	n.transcribeBy[from] = true
	return func() {
		n.transcribeMu.Lock()
		delete(n.transcribeBy, from)
		n.transcribeMu.Unlock()
		<-n.transcribeIn
	}, nil
}

// handleTranscribe transkribiert für einen Nachbarn. Jeder gekoppelte Nachbar darf das, eine Anfrage zur Zeit; eine
// läuft, TranscribeQueue warten, weitere lehnt der Rechner ab. Schließt der Nachbar die Verbindung, endet die
// Transkription mit ihr.
func (n *Node) handleTranscribe(ctx context.Context, r *channel.Request) channel.Response {
	if n.backend == nil {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("kein Diktat-Backend")
		}
		return channel.Response{Err: reason}
	}
	release, err := n.takeTranscribeSlot(r.From.Name)
	if err != nil {
		return channel.Response{Err: err}
	}
	defer release()
	wav, err := readAll(r, dictation.MaxWAV)
	if err != nil {
		return channel.Response{Err: err}
	}
	ctx, cancel := r.UntilHangup(ctx)
	defer cancel()
	text, err := n.transcribeLocal(ctx, wav)
	if err != nil {
		return channel.Response{Err: err}
	}
	n.log.Printf("Diktat für %s transkribiert (%d Zeichen)", r.From.Name, len(text))
	return channel.Response{Body: []byte(text)}
}

// lendsMic sagt, ob Nachbarn hier aufnehmen dürfen (diktat.mikro_verleihen): „alle“, „aus“, oder „platz“ (Standard):
// nur der Platz-Rechner verleiht sein Mikrofon, passend zu diktat.mikro = platz auf den anderen Rechnern.
func (n *Node) lendsMic() bool {
	switch n.cfg.Dictation.Lend {
	case config.LendAll:
		return true
	case config.LendOff:
		return false
	default:
		return n.cfg.Seat
	}
}

func (n *Node) handleRecord(ctx context.Context, r *channel.Request) channel.Response {
	if n.desk == nil || n.desk.Recorder == nil {
		return channel.Response{Err: errors.New("hier gibt es kein Aufnahme-Programm")}
	}
	who := r.From.Name
	switch r.Meta["aktion"] {
	case "start":
		if !n.lendsMic() {
			return channel.Response{Err: fmt.Errorf("das Mikrofon von %s ist für Nachbarn ausgeschaltet (Einstellung diktat.mikro_verleihen)", n.cfg.Name)}
		}
		n.recMu.Lock() // Prüfen, Starten und Eintragen sind ein Schritt: höchstens ein Rekorder je Nachbar
		defer n.recMu.Unlock()
		if p, ok := n.store.Get(who); !ok || p.Fingerprint != r.From.Fingerprint {
			return channel.Response{Err: errors.New("nicht mehr gekoppelt")}
		}
		n.dropRecording(who)
		path := filepath.Join(n.tmp, fmt.Sprintf("seamwalk-fuer-%s-%d.wav", who, time.Now().UnixNano()))
		stop, err := n.desk.Recorder.Start(context.WithoutCancel(ctx), path)
		if err != nil {
			return channel.Response{Err: err}
		}
		stop = n.limitRecording(stop)
		n.mu.Lock()
		n.recordings[who] = &recording{path: path, stop: stop}
		n.mu.Unlock()
		n.log.Printf("Mikrofon nimmt für %s auf", who)
		n.desk.Notify("Mikrofon", who+" nimmt über dieses Mikrofon auf")
		return channel.Response{}
	case "stopp":
		n.recMu.Lock()
		defer n.recMu.Unlock()
		n.mu.Lock()
		rec := n.recordings[who]
		delete(n.recordings, who)
		n.mu.Unlock()
		if rec == nil {
			return channel.Response{Err: errors.New("keine laufende Aufnahme")}
		}
		defer os.Remove(rec.path)
		if err := rec.stop(); err != nil {
			return channel.Response{Err: err}
		}
		wav, err := os.ReadFile(rec.path)
		if err != nil {
			return channel.Response{Err: err}
		}
		return channel.Response{Body: wav}
	}
	return channel.Response{Err: fmt.Errorf("unbekannte Aktion %q", r.Meta["aktion"])}
}

// typedText macht ein Transkript zu einer Zeile ohne Steuerzeichen, bevor es hier getippt wird: Ein Zeilenumbruch
// wäre ein Enter, und ein Nachbar soll über das Diktat keinen Befehl abschicken können – weder als
// Transkriptions-Rechner noch als Mikro-Rechner, dessen Aufnahme das eigene Backend transkribiert.
func typedText(s string) string {
	return strings.TrimSpace(ui.Clean(s))
}
