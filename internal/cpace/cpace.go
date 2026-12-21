// Package cpace ist CPace nach draft-irtf-cfrg-cpace-21, Suite CPACE-RISTR255-SHA512 (Gruppe ristretto255 nach
// RFC 9496, Hash SHA-512), im Ablauf Initiator/Responder. Die Funktionen tragen die Namen des Entwurfs, damit jede
// gegen seinen Text gelesen werden kann; die Testvektoren aus Anhang A.1 und B.3 prüfen jeden Schritt Byte für Byte
// (cpace_test.go). Die Gruppenarithmetik kommt aus github.com/gtank/ristretto255 (konstante Laufzeit); dieses Paket
// rechnet selbst nichts auf der Kurve.
//
// seamwalk koppelt damit: Der beitretende Rechner ist A (Start), der wartende B (Exchange). A wählt die sid zufällig
// und schickt sie mit Ya; CI bindet beide Rollen und die Protokollversion. Die ausdrückliche Schlüsselbestätigung
// (Abschnitt 10.4) übernimmt die Kopplung selbst: Beide Seiten versiegeln ihr Hello mit Schlüsseln aus dem ISK, eine
// falsche Seite kann es nicht öffnen.
package cpace

import (
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"io"

	"github.com/gtank/ristretto255"
)

// DSI ist die Bereichstrennung der Gruppe ristretto255 (Abschnitt 8.3).
const DSI = "CPaceRistretto255"

const (
	sInBytes  = 128 // Eingabeblock von SHA-512 (H.s_in_bytes)
	elemSize  = 32  // Kodierung eines Gruppenelements und eines Skalars
	sidSize   = 16  // Länge der sid, die A zieht
	maxFieldN = 1 << 16
)

// ErrInvalid heißt: Die Nachricht der Gegenseite ist kein gültiges Element, ergibt das neutrale Element oder ist
// falsch aufgebaut. Der Austausch bricht dann ab (Abschnitt 7.2, „MUST abort if K=G.I“).
var ErrInvalid = errors.New("cpace: ungültige Nachricht der Gegenseite")

// PrependLen setzt die Länge von data als LEB128 davor (Anhang A.1.1).
func PrependLen(data []byte) []byte {
	n := len(data)
	var out []byte
	for {
		if n < 128 {
			out = append(out, byte(n))
		} else {
			out = append(out, byte(n&0x7f)|0x80)
		}
		n >>= 7
		if n == 0 {
			break
		}
	}
	return append(out, data...)
}

// LVCat hängt die Felder mit vorangestellter Länge aneinander (Anhang A.1.3).
func LVCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, PrependLen(p)...)
	}
	return out
}

// GeneratorString ist lv_cat(DSI, PRS, zero_bytes(len_zpad), CI, sid) (Abschnitt 8.1, Anhang A.2).
func GeneratorString(dsi, prs, ci, sid []byte) []byte {
	zpad := sInBytes - 1 - len(PrependLen(prs)) - len(PrependLen(dsi))
	if zpad < 0 {
		zpad = 0
	}
	return LVCat(dsi, prs, make([]byte, zpad), ci, sid)
}

// CalculateGenerator ist der Erzeuger g: element_derivation über SHA-512 der GeneratorString (Abschnitt 8.3).
func CalculateGenerator(prs, ci, sid []byte) *ristretto255.Element {
	h := sha512.Sum512(GeneratorString([]byte(DSI), prs, ci, sid))
	return ristretto255.NewElement().FromUniformBytes(h[:])
}

// SampleScalar zieht einen Skalar wie empfohlen: 32 Zufallsbytes, die Bits über 252 gelöscht, little-endian. Damit
// liegt er immer unter der Gruppenordnung; null wird neu gezogen.
func SampleScalar(r io.Reader) (*ristretto255.Scalar, error) {
	b := make([]byte, elemSize)
	for {
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		b[31] &= 0x0f
		s, err := ristretto255.NewScalar().SetCanonicalBytes(b)
		if err != nil {
			return nil, err
		}
		if s.Equal(ristretto255.NewScalar()) == 0 {
			return s, nil
		}
	}
}

// ScalarMult ist encode(y·g).
func ScalarMult(y *ristretto255.Scalar, g *ristretto255.Element) []byte {
	return ristretto255.NewElement().ScalarMult(y, g).Bytes()
}

// identity ist die Kodierung des neutralen Elements (G.I).
var identity = ristretto255.NewIdentityElement().Bytes()

// ScalarMultVfy ist encode(y·decode(X)); lässt sich X nicht dekodieren, ist das Ergebnis G.I (Abschnitt 8.3).
func ScalarMultVfy(y *ristretto255.Scalar, x []byte) []byte {
	e, err := ristretto255.NewElement().SetCanonicalBytes(x)
	if err != nil {
		return append([]byte(nil), identity...)
	}
	return ristretto255.NewElement().ScalarMult(y, e).Bytes()
}

// TranscriptIR ist lv_cat(Ya,ADa) || lv_cat(Yb,ADb) (Anhang A.3.4).
func TranscriptIR(ya, ada, yb, adb []byte) []byte {
	return append(LVCat(ya, ada), LVCat(yb, adb)...)
}

// ISK ist H.hash(lv_cat(DSI||"_ISK", sid, K) || transcript) (Abschnitt 7.2).
func ISK(sid, k, transcript []byte) []byte {
	h := sha512.New()
	h.Write(LVCat([]byte(DSI+"_ISK"), sid, k))
	h.Write(transcript)
	return h.Sum(nil)
}

// deriveISK prüft K und leitet den ISK ab.
func deriveISK(y *ristretto255.Scalar, other, sid, transcript []byte) ([]byte, error) {
	k := ScalarMultVfy(y, other)
	if string(k) == string(identity) {
		return nil, ErrInvalid
	}
	return ISK(sid, k, transcript), nil
}

// State ist A nach dem Senden, bis die Antwort von B kommt.
type State struct {
	y        *ristretto255.Scalar
	sid, ya  []byte
	ada      []byte
	finished bool
}

// Start beginnt als A: Es zieht sid und ya und liefert die Nachricht an B, lv_cat(sid, Ya, ADa).
func Start(prs, ci, ada []byte) (msgA []byte, st *State, err error) {
	return start(rand.Reader, prs, ci, ada)
}

func start(r io.Reader, prs, ci, ada []byte) ([]byte, *State, error) {
	if len(ci) >= maxFieldN || len(ada) >= maxFieldN {
		return nil, nil, errors.New("cpace: CI oder AD zu lang")
	}
	sid := make([]byte, sidSize)
	if _, err := io.ReadFull(r, sid); err != nil {
		return nil, nil, err
	}
	y, err := SampleScalar(r)
	if err != nil {
		return nil, nil, err
	}
	ya := ScalarMult(y, CalculateGenerator(prs, ci, sid))
	return LVCat(sid, ya, ada), &State{y: y, sid: sid, ya: ya, ada: append([]byte(nil), ada...)}, nil
}

// Exchange antwortet als B auf msgA: Es liefert die Antwort lv_cat(Yb, ADb) und den ISK. Eine ungültige msgA ergibt
// ErrInvalid und keinen Schlüssel.
func Exchange(prs, ci, msgA, adb []byte) (msgB, isk []byte, err error) {
	return exchange(rand.Reader, prs, ci, msgA, adb)
}

func exchange(r io.Reader, prs, ci, msgA, adb []byte) ([]byte, []byte, error) {
	f, ok := splitLV(msgA, 3)
	if !ok || len(f[0]) != sidSize || len(f[1]) != elemSize || len(adb) >= maxFieldN {
		return nil, nil, ErrInvalid
	}
	sid, ya, ada := f[0], f[1], f[2]
	y, err := SampleScalar(r)
	if err != nil {
		return nil, nil, err
	}
	yb := ScalarMult(y, CalculateGenerator(prs, ci, sid))
	isk, err := deriveISK(y, ya, sid, TranscriptIR(ya, ada, yb, adb))
	if err != nil {
		return nil, nil, err
	}
	return LVCat(yb, adb), isk, nil
}

// Finish verarbeitet die Antwort von B und liefert den ISK. Ein State gilt für genau eine Antwort.
func (s *State) Finish(msgB []byte) ([]byte, error) {
	if s.finished {
		return nil, errors.New("cpace: Austausch schon beendet")
	}
	s.finished = true
	f, ok := splitLV(msgB, 2)
	if !ok || len(f[0]) != elemSize {
		return nil, ErrInvalid
	}
	return deriveISK(s.y, f[0], s.sid, TranscriptIR(s.ya, s.ada, f[0], f[1]))
}

// splitLV zerlegt genau n Felder aus lv_cat; Längen mit mehr als drei LEB128-Bytes, überlange Kodierungen und Reste
// gelten als ungültig.
func splitLV(b []byte, n int) ([][]byte, bool) {
	out := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		l, used, ok := leb128(b)
		if !ok || l > len(b)-used {
			return nil, false
		}
		out = append(out, b[used:used+l])
		b = b[used+l:]
	}
	return out, len(b) == 0
}

func leb128(b []byte) (n, used int, ok bool) {
	shift := 0
	for i := 0; i < len(b) && i < 3; i++ {
		c := b[i]
		n |= int(c&0x7f) << shift
		if c&0x80 == 0 {
			if i > 0 && c == 0 {
				return 0, 0, false // überlange Kodierung: dieselbe Länge hätte weniger Bytes
			}
			return n, i + 1, true
		}
		shift += 7
	}
	return 0, 0, false
}
