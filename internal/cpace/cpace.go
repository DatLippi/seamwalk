// Package cpace is CPace after draft-irtf-cfrg-cpace-21, suite CPACE-RISTR255-SHA512 (group ristretto255 after
// RFC 9496, hash SHA-512), in the initiator/responder flow. The functions carry the draft's names so that each can be
// read against its text; the test vectors from appendix A.1 and B.3 check every step byte for byte (cpace_test.go).
// The group arithmetic comes from github.com/gtank/ristretto255 (constant time); this package computes nothing on the
// curve itself.
//
// seamwalk pairs with it: the joining machine is A (Start), the waiting one B (Exchange). A picks the sid at random
// and sends it with Ya; CI binds both roles and the protocol version. The pairing itself takes care of the explicit
// key confirmation (section 10.4): both sides seal their hello with keys from the ISK, a wrong side cannot open it.
package cpace

import (
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"io"

	"github.com/gtank/ristretto255"
)

// DSI is the domain separation of the group ristretto255 (section 8.3).
const DSI = "CPaceRistretto255"

const (
	sInBytes  = 128 // input block of SHA-512 (H.s_in_bytes)
	elemSize  = 32  // encoding of a group element and of a scalar
	sidSize   = 16  // length of the sid that A draws
	maxFieldN = 1 << 16
)

// ErrInvalid means: the other side's message is not a valid element, yields the neutral element or is malformed.
// The exchange then aborts (section 7.2, "MUST abort if K=G.I").
var ErrInvalid = errors.New("cpace: invalid message from the other side")

// PrependLen puts the length of data in front as LEB128 (appendix A.1.1).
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

// LVCat concatenates the fields, each prefixed with its length (appendix A.1.3).
func LVCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, PrependLen(p)...)
	}
	return out
}

// GeneratorString is lv_cat(DSI, PRS, zero_bytes(len_zpad), CI, sid) (section 8.1, appendix A.2).
func GeneratorString(dsi, prs, ci, sid []byte) []byte {
	zpad := sInBytes - 1 - len(PrependLen(prs)) - len(PrependLen(dsi))
	if zpad < 0 {
		zpad = 0
	}
	return LVCat(dsi, prs, make([]byte, zpad), ci, sid)
}

// CalculateGenerator is the generator g: element_derivation over SHA-512 of the GeneratorString (section 8.3).
func CalculateGenerator(prs, ci, sid []byte) *ristretto255.Element {
	h := sha512.Sum512(GeneratorString([]byte(DSI), prs, ci, sid))
	return ristretto255.NewElement().FromUniformBytes(h[:])
}

// SampleScalar draws a scalar as recommended: 32 random bytes, the bits above 252 cleared, little-endian. So it is
// always below the group order; zero is drawn again.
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

// ScalarMult is encode(y·g).
func ScalarMult(y *ristretto255.Scalar, g *ristretto255.Element) []byte {
	return ristretto255.NewElement().ScalarMult(y, g).Bytes()
}

// identity is the encoding of the neutral element (G.I).
var identity = ristretto255.NewIdentityElement().Bytes()

// ScalarMultVfy is encode(y·decode(X)); if X cannot be decoded, the result is G.I (section 8.3).
func ScalarMultVfy(y *ristretto255.Scalar, x []byte) []byte {
	e, err := ristretto255.NewElement().SetCanonicalBytes(x)
	if err != nil {
		return append([]byte(nil), identity...)
	}
	return ristretto255.NewElement().ScalarMult(y, e).Bytes()
}

// TranscriptIR is lv_cat(Ya,ADa) || lv_cat(Yb,ADb) (appendix A.3.4).
func TranscriptIR(ya, ada, yb, adb []byte) []byte {
	return append(LVCat(ya, ada), LVCat(yb, adb)...)
}

// ISK is H.hash(lv_cat(DSI||"_ISK", sid, K) || transcript) (section 7.2).
func ISK(sid, k, transcript []byte) []byte {
	h := sha512.New()
	h.Write(LVCat([]byte(DSI+"_ISK"), sid, k))
	h.Write(transcript)
	return h.Sum(nil)
}

// deriveISK checks K and derives the ISK.
func deriveISK(y *ristretto255.Scalar, other, sid, transcript []byte) ([]byte, error) {
	k := ScalarMultVfy(y, other)
	if string(k) == string(identity) {
		return nil, ErrInvalid
	}
	return ISK(sid, k, transcript), nil
}

// State is A after sending, until B's answer arrives.
type State struct {
	y        *ristretto255.Scalar
	sid, ya  []byte
	ada      []byte
	finished bool
}

// Start begins as A: it draws sid and ya and returns the message to B, lv_cat(sid, Ya, ADa).
func Start(prs, ci, ada []byte) (msgA []byte, st *State, err error) {
	return start(rand.Reader, prs, ci, ada)
}

func start(r io.Reader, prs, ci, ada []byte) ([]byte, *State, error) {
	if len(ci) >= maxFieldN || len(ada) >= maxFieldN {
		return nil, nil, errors.New("cpace: CI or AD too long")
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

// Exchange answers msgA as B: it returns the answer lv_cat(Yb, ADb) and the ISK. An invalid msgA gives ErrInvalid
// and no key.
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

// Finish processes B's answer and returns the ISK. A State is good for exactly one answer.
func (s *State) Finish(msgB []byte) ([]byte, error) {
	if s.finished {
		return nil, errors.New("cpace: exchange already finished")
	}
	s.finished = true
	f, ok := splitLV(msgB, 2)
	if !ok || len(f[0]) != elemSize {
		return nil, ErrInvalid
	}
	return deriveISK(s.y, f[0], s.sid, TranscriptIR(s.ya, s.ada, f[0], f[1]))
}

// splitLV splits exactly n fields out of lv_cat; lengths with more than three LEB128 bytes, overlong encodings and
// leftovers count as invalid.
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
				return 0, 0, false // overlong encoding: the same length would have fewer bytes
			}
			return n, i + 1, true
		}
		shift += 7
	}
	return 0, 0, false
}
