// Dictation: recording, lending the mic, transcription (one at a time, a short queue with one place per neighbor),
// pasting. Every transcript, remote or local, is cleaned before typing (typedText); if the tool cannot type it
// (ydotool and umlauts), it goes into the clipboard.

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

// ---- Dictation ----

// micNode returns on which machine to record ("" = here).
// „seat“ means: on the seat machine, and only a machine that reports as such and is controlling this machine right
// now (running visit from it) counts as that. The claim in the ping alone is not enough, otherwise every neighbor
// that claims it would take the dictation; the visitor, on the other hand, types here anyway. Without such a visit it
// records here.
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

// DictationResult is what a toggle did.
type DictationResult struct {
	Phase    string `json:"phase"`
	Text     string `json:"text,omitempty"`
	Mic      string `json:"mic"`
	Server   string `json:"server,omitempty"`
	Fallback bool   `json:"fallback,omitempty"`
	Note     string `json:"note,omitempty"`
	// Clipboard: the text was not typed but is in the clipboard (the tool could not type it).
	Clipboard bool `json:"clipboard,omitempty"`
}

// ToggleDictation starts the recording or ends it, has it transcribed and pastes the text here.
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
		return DictationResult{Phase: phase}, errors.New("dictation is being transcribed right now – wait a moment")
	}
}

func (n *Node) startDictation(ctx context.Context) (DictationResult, error) {
	// Without a transcription machine and without an own backend the recording would be in vain: do not start at all.
	if srv := n.cfg.Dictation.Server; n.backend == nil && (srv == "" || srv == n.cfg.Name) {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("no dictation backend")
		}
		return DictationResult{Phase: DictReady}, fmt.Errorf("dictation not possible, the recording was not even started: %v", reason)
	}
	mic := n.micNode()
	res := DictationResult{Phase: DictRecording, Mic: n.cfg.Name}
	n.mu.Lock()
	defer n.publish()
	defer n.mu.Unlock()
	if mic == "" {
		if n.desk == nil || n.desk.Recorder == nil {
			return res, errors.New("no recording program (pw-record or parecord)")
		}
		path := filepath.Join(n.tmp, fmt.Sprintf("seamwalk-dictation-%d.wav", time.Now().UnixNano()))
		stop, err := n.desk.Recorder.Start(ctx, path)
		if err != nil {
			return res, fmt.Errorf("starting the recording: %w", err)
		}
		stop = n.limitRecording(stop)
		n.dict = dictState{phase: DictRecording, stopSelf: stop, path: path}
		return res, nil
	}
	p, ok := n.store.Get(mic)
	if !ok {
		return res, fmt.Errorf("mic machine %q is not paired", mic)
	}
	n.mu.Unlock()
	_, _, err := n.client.Call(ctx, p, "record", map[string]string{"action": "start"}, nil, 0, 1<<10)
	n.mu.Lock()
	if err != nil {
		return res, fmt.Errorf("recording on %s: %w", mic, err)
	}
	n.dict = dictState{phase: DictRecording, micNode: mic}
	res.Mic = mic
	return res, nil
}

// limitRecording ends a recording by itself after dictation.MaxRecording, so that a forgotten dictation does not grow
// beyond the limit of the transcription machine. stop may be called any number of times afterwards.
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
			n.log.Printf("recording ended after %s – the next press transcribes", limit.Round(time.Second))
			if n.desk != nil {
				n.desk.Notify("Recording ended", "Ten minutes are full – the next press transcribes what has been recorded so far.")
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
			return res, fmt.Errorf("ending the recording: %w", err)
		}
	} else {
		res.Mic = st.micNode
		p, ok := n.store.Get(st.micNode)
		if !ok {
			return res, fmt.Errorf("mic machine %q no longer paired", st.micNode)
		}
		var err error
		_, wav, err = n.client.Call(ctx, p, "record", map[string]string{"action": "stop"}, nil, 0, dictation.MaxWAV)
		if err != nil {
			return res, fmt.Errorf("fetching the recording from %s: %w", st.micNode, err)
		}
	}
	text, server, fallback, err := n.transcribe(ctx, wav)
	text = typedText(text) // also local: the own backend may be hearing a neighbor's recording
	res.Server, res.Fallback = server, fallback != nil
	if err != nil {
		if n.desk != nil {
			n.desk.Notify("Dictation failed", err.Error())
		}
		return res, err
	}
	res.Text = text
	if fallback != nil {
		res.Note = fallbackNote(fallback)
		if n.desk != nil {
			n.desk.Notify("Dictation", res.Note)
		}
	}
	if text == "" {
		res.Note = "nothing understood"
		return res, nil
	}
	if n.desk == nil || n.desk.Typer == nil {
		return res, errors.New("no program for pasting (wtype, ydotool or xdotool)")
	}
	err = n.desk.Typer.Type(ctx, text)
	if errors.Is(err, desktop.ErrNotTypable) && n.desk.Clipboard != nil {
		if cerr := n.desk.Clipboard.Write(ctx, desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte(text)}); cerr != nil {
			return res, fmt.Errorf("pasting: %w; putting it into the clipboard failed too: %v", err, cerr)
		}
		res.Clipboard = true
		res.Note = joinNote(res.Note, err.Error()+" – the text is in the clipboard, paste it with Ctrl+V")
		n.desk.Notify("Dictation", res.Note)
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("pasting: %w", err)
	}
	return res, nil
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// transcribe sends the recording to the transcription machine; if it is gone or refuses, the own backend takes it.
// fallback is then the reason why it was not the transcription machine, otherwise nil.
func (n *Node) transcribe(ctx context.Context, wav []byte) (text, server string, fallback, err error) {
	srv := n.cfg.Dictation.Server
	if srv != "" && srv != n.cfg.Name {
		p, ok := n.store.Get(srv)
		if ok {
			_, out, cerr := n.client.Call(ctx, p, "transcribe", nil, strings.NewReader(string(wav)), int64(len(wav)), 1<<20)
			if cerr == nil {
				return string(out), srv, nil, nil
			}
			n.log.Printf("transcription on %s: %v", srv, cerr)
			fallback = cerr
		} else {
			fallback = fmt.Errorf("transcription machine %q is not paired", srv)
		}
	}
	if n.backend == nil {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("no backend")
		}
		if fallback != nil {
			return "", srv, fallback, fmt.Errorf("%v; locally it does not work either: %v", fallback, reason)
		}
		return "", "", nil, fmt.Errorf("dictation: %v", reason)
	}
	t, lerr := n.transcribeLocal(ctx, wav)
	return t, n.cfg.Name, fallback, lerr
}

// fallbackNote says why it was transcribed locally: a transcription machine that answered and refused (say with a
// full queue) does not mean „unreachable“.
func fallbackNote(why error) string {
	var re *channel.RemoteError
	if errors.As(why, &re) {
		return fmt.Sprintf("transcription machine %s refused (%s) – transcribed locally", re.Peer, ui.Clean(re.Msg))
	}
	return "transcription machine unreachable – transcribed locally"
}

// TranscribeQueue is the number of transcriptions from neighbors that may wait behind the running one (one per
// neighbor); every further one is refused at once. A transcription occupies the machine (whisper.cpp loads the model
// per call), so only one ever runs.
const TranscribeQueue = 2

// transcribeLocal transcribes with the own backend. Only one transcription runs at a time; the next one waits until
// it is done or ctx ends.
func (n *Node) transcribeLocal(ctx context.Context, wav []byte) (string, error) {
	if err := ctx.Err(); err != nil { // otherwise select picks at random, even if ctx has already ended
		return "", fmt.Errorf("transcription cancelled before its turn: %w", err)
	}
	select {
	case n.transcribeRun <- struct{}{}:
	case <-ctx.Done():
		return "", fmt.Errorf("transcription cancelled before its turn: %w", ctx.Err())
	}
	defer func() { <-n.transcribeRun }()
	f, err := os.CreateTemp(n.tmp, "seamwalk-transcript-*.wav")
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

// takeTranscribeSlot takes one of the 1+TranscribeQueue places for neighbor from, without waiting. Each neighbor holds
// at most one place (one request at a time), so the neighbors share the queue and none occupies it alone. release
// frees the place.
func (n *Node) takeTranscribeSlot(from string) (release func(), err error) {
	n.transcribeMu.Lock()
	defer n.transcribeMu.Unlock()
	if n.transcribeBy[from] {
		return nil, fmt.Errorf("a transcription for %s is already waiting or running on %s – let that one finish first", from, n.cfg.Name)
	}
	select {
	case n.transcribeIn <- struct{}{}:
	default:
		return nil, fmt.Errorf("the transcription queue on %s is full (%d places taken) – try again in a moment", n.cfg.Name, 1+TranscribeQueue)
	}
	n.transcribeBy[from] = true
	return func() {
		n.transcribeMu.Lock()
		delete(n.transcribeBy, from)
		n.transcribeMu.Unlock()
		<-n.transcribeIn
	}, nil
}

// handleTranscribe transcribes for a neighbor. Every paired neighbor may do so, one request at a time; one runs,
// TranscribeQueue wait, the machine refuses further ones. If the neighbor closes the connection, the transcription
// ends with it.
func (n *Node) handleTranscribe(ctx context.Context, r *channel.Request) channel.Response {
	if n.backend == nil {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("no dictation backend")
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
	n.log.Printf("dictation for %s transcribed (%d characters)", r.From.Name, len(text))
	return channel.Response{Body: []byte(text)}
}

// lendsMic says whether neighbors may record here (dictation.lend_mic): „all“, „off“, or „seat“ (default): only the
// seat machine lends its microphone, matching dictation.mic = seat on the other machines.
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
		return channel.Response{Err: errors.New("there is no recording program here")}
	}
	who := r.From.Name
	switch r.Meta["action"] {
	case "start":
		if !n.lendsMic() {
			return channel.Response{Err: fmt.Errorf("the microphone of %s is turned off for neighbors (setting dictation.lend_mic)", n.cfg.Name)}
		}
		n.recMu.Lock() // checking, starting and registering are one step: at most one recorder per neighbor
		defer n.recMu.Unlock()
		if p, ok := n.store.Get(who); !ok || p.Fingerprint != r.From.Fingerprint {
			return channel.Response{Err: errors.New("no longer paired")}
		}
		n.dropRecording(who)
		path := filepath.Join(n.tmp, fmt.Sprintf("seamwalk-for-%s-%d.wav", who, time.Now().UnixNano()))
		stop, err := n.desk.Recorder.Start(context.WithoutCancel(ctx), path)
		if err != nil {
			return channel.Response{Err: err}
		}
		stop = n.limitRecording(stop)
		n.mu.Lock()
		n.recordings[who] = &recording{path: path, stop: stop}
		n.mu.Unlock()
		n.log.Printf("microphone records for %s", who)
		n.desk.Notify("Microphone", who+" records through this microphone")
		return channel.Response{}
	case "stop":
		n.recMu.Lock()
		defer n.recMu.Unlock()
		n.mu.Lock()
		rec := n.recordings[who]
		delete(n.recordings, who)
		n.mu.Unlock()
		if rec == nil {
			return channel.Response{Err: errors.New("no running recording")}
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
	return channel.Response{Err: fmt.Errorf("unknown action %q", r.Meta["action"])}
}

// typedText makes a transcript a line without control characters before it is typed here: a line break would be an
// Enter, and a neighbor should not be able to send a command through dictation – neither as the transcription
// machine nor as the mic machine whose recording the own backend transcribes.
func typedText(s string) string {
	return strings.TrimSpace(ui.Clean(s))
}
