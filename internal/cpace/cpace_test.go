package cpace

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/gtank/ristretto255"
)

// Die Werte stammen aus draft-irtf-cfrg-cpace-21, Anhang A.1 und B.3 (CPACE-RISTR255-SHA512).

func hx(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func scalar(t testing.TB, s string) *ristretto255.Scalar {
	t.Helper()
	x, err := ristretto255.NewScalar().SetCanonicalBytes(hx(t, s))
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestPrependLenVectors(t *testing.T) { // A.1.2
	seq := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i)
		}
		return b
	}
	for _, tc := range []struct {
		in   []byte
		want []byte
	}{
		{nil, hx(t, "00")},
		{[]byte("1234"), hx(t, "0431323334")},
		{seq(127), append(hx(t, "7f"), seq(127)...)},
		{seq(128), append(hx(t, "8001"), seq(128)...)},
	} {
		if got := PrependLen(tc.in); !bytes.Equal(got, tc.want) {
			t.Fatalf("prepend_len(%d Bytes) = %x, erwartet %x", len(tc.in), got, tc.want)
		}
	}
}

func TestLVCatVector(t *testing.T) { // A.1.4
	got := LVCat([]byte("1234"), []byte("5"), nil, []byte("678"))
	if want := hx(t, "043132333401350003363738"); !bytes.Equal(got, want) {
		t.Fatalf("lv_cat = %x, erwartet %x", got, want)
	}
}

func TestTranscriptIRVectors(t *testing.T) { // A.3.5
	if got, want := TranscriptIR([]byte("123"), []byte("PartyA"), []byte("234"), []byte("PartyB")), hx(t, "03313233065061727479410332333406506172747942"); !bytes.Equal(got, want) {
		t.Fatalf("transcript_ir = %x", got)
	}
	if got, want := TranscriptIR([]byte("3456"), []byte("PartyA"), []byte("2345"), []byte("PartyB")), hx(t, "043334353606506172747941043233343506506172747942"); !bytes.Equal(got, want) {
		t.Fatalf("transcript_ir = %x", got)
	}
}

// Eingaben aus B.3.1.
var (
	vPRS = []byte("Password")
	vCI  = "0b415f696e69746961746f720b425f726573706f6e646572"
	vSID = "7e4b4791d6a8ef019b936c79fb7f2c57"
	vYa  = "da3d23700a9e5699258aef94dc060dfda5ebb61f02a5ea77fad53f4ff0976d08"
	vYb  = "d2316b454718c35362d83d69df6320f38578ed5984651435e2949762d900b80d"
	vISK = `b69effbf61b51d56401c0f65601abe428de8206feaaf0e32198896dc
	        ae7b35cd2b38950a39dfd5d4a79164614c2984f7daa460b588c1e80c
	        3fa2068af7900447`
)

func TestGeneratorVector(t *testing.T) { // B.3.1
	ci, sid := hx(t, vCI), hx(t, vSID)
	gs := GeneratorString([]byte(DSI), vPRS, ci, sid)
	want := hx(t, `11435061636552697374726574746f3235350850617373776f726464`)
	want = append(want, make([]byte, 100)...)
	want = append(want, hx(t, `180b415f696e69746961746f720b425f726573706f6e646572107e4b4791d6a8ef019b936c79fb7f2c57`)...)
	if !bytes.Equal(gs, want) {
		t.Fatalf("generator_string = %x", gs)
	}
	g := CalculateGenerator(vPRS, ci, sid)
	if got, want := g.Bytes(), hx(t, "222b6b195fe84b1652badb6f6a3ae3d24341e7306967f0b8115b40d5698c7e56"); !bytes.Equal(got, want) {
		t.Fatalf("g = %x", got)
	}
}

func TestExchangeVectors(t *testing.T) { // B.3.2–B.3.5
	ci, sid := hx(t, vCI), hx(t, vSID)
	g := CalculateGenerator(vPRS, ci, sid)
	ya, yb := scalar(t, vYa), scalar(t, vYb)
	Ya, Yb := ScalarMult(ya, g), ScalarMult(yb, g)
	if want := hx(t, "d6bac480f2c386c394efc7c47adb9925dcd2630b64f240c50f8d0eec482b9157"); !bytes.Equal(Ya, want) {
		t.Fatalf("Ya = %x", Ya)
	}
	if want := hx(t, "3ea7e0b19560d7c0b0f5734f63b955286dfa8232b5ebe63324e2d9e7433f7258"); !bytes.Equal(Yb, want) {
		t.Fatalf("Yb = %x", Yb)
	}
	wantK := hx(t, "80b69a8a76457ab6a4d7f887a4bf6b55a2f80ac19c333f917a05fc9887c8b40f")
	if k := ScalarMultVfy(ya, Yb); !bytes.Equal(k, wantK) {
		t.Fatalf("K bei A = %x", k)
	}
	if k := ScalarMultVfy(yb, Ya); !bytes.Equal(k, wantK) {
		t.Fatalf("K bei B = %x", k)
	}
	tr := TranscriptIR(Ya, []byte("ADa"), Yb, []byte("ADb"))
	if want := hx(t, `20d6bac480f2c386c394efc7c47adb9925dcd2630b64f240c50f8d0eec482b915703414461
	                  203ea7e0b19560d7c0b0f5734f63b955286dfa8232b5ebe63324e2d9e7433f725803414462`); !bytes.Equal(tr, want) {
		t.Fatalf("transcript_ir = %x", tr)
	}
	if isk := ISK(sid, wantK, tr); !bytes.Equal(isk, hx(t, vISK)) {
		t.Fatalf("ISK = %x", isk)
	}
}

// Der ganze Austausch über Start/Exchange/Finish mit den Skalaren und der sid des Entwurfs endet im ISK des Entwurfs.
func TestWholeExchangeReachesDraftISK(t *testing.T) {
	ci := hx(t, vCI)
	msgA, st, err := start(bytes.NewReader(append(hx(t, vSID), hx(t, vYa)...)), vPRS, ci, []byte("ADa"))
	if err != nil {
		t.Fatal(err)
	}
	msgB, iskB, err := exchange(bytes.NewReader(hx(t, vYb)), vPRS, ci, msgA, []byte("ADb"))
	if err != nil {
		t.Fatal(err)
	}
	iskA, err := st.Finish(msgB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(iskA, hx(t, vISK)) || !bytes.Equal(iskB, hx(t, vISK)) {
		t.Fatalf("ISK A=%x B=%x", iskA, iskB)
	}
	if _, err := st.Finish(msgB); err == nil {
		t.Fatal("ein State nahm eine zweite Antwort an")
	}
}

func TestScalarMultVfyVectors(t *testing.T) { // B.3.10, B.3.11
	s := scalar(t, "7cd0e075fa7955ba52c02759a6c90dbbfc10e6d40aea8d283e407d88cf538a05")
	want := hx(t, "7c13645fe790a468f62c39beb7388e541d8405d1ade69d1778c5fe3e7f6b600e")
	if got := ScalarMultVfy(s, hx(t, "2c3c6b8c4f3800e7aef6864025b4ed79bd599117e427c41bd47d93d654b4a51c")); !bytes.Equal(got, want) {
		t.Fatalf("scalar_mult_vfy gültig = %x", got)
	}
	for _, bad := range []string{
		"2b3c6b8c4f3800e7aef6864025b4ed79bd599117e427c41bd47d93d654b4a51c",
		"0000000000000000000000000000000000000000000000000000000000000000",
	} {
		if got := ScalarMultVfy(s, hx(t, bad)); !bytes.Equal(got, identity) {
			t.Fatalf("scalar_mult_vfy(%s) = %x, erwartet G.I", bad, got)
		}
	}
}

// Ein ungültiges Ya oder Yb bricht auf der jeweils anderen Seite ab.
func TestInvalidSharesAbort(t *testing.T) {
	ci := []byte("ci")
	sid := bytes.Repeat([]byte{1}, sidSize)
	for _, bad := range [][]byte{hx(t, "2b3c6b8c4f3800e7aef6864025b4ed79bd599117e427c41bd47d93d654b4a51c"), make([]byte, 32)} {
		if _, _, err := Exchange([]byte("123456"), ci, LVCat(sid, bad, nil), nil); err != ErrInvalid {
			t.Fatalf("B nahm Ya=%x an: %v", bad, err)
		}
		_, st, err := Start([]byte("123456"), ci, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Finish(LVCat(bad, nil)); err != ErrInvalid {
			t.Fatalf("A nahm Yb=%x an: %v", bad, err)
		}
	}
}

func TestMalformedMessagesRefused(t *testing.T) {
	_, st, _ := Start([]byte("123456"), nil, nil)
	ya := ScalarMult(scalar(t, vYa), CalculateGenerator([]byte("123456"), nil, make([]byte, sidSize)))
	for name, m := range map[string][]byte{
		"leer":            nil,
		"sid zu kurz":     LVCat(make([]byte, 15), ya, nil),
		"Ya zu kurz":      LVCat(make([]byte, sidSize), ya[:31], nil),
		"Rest":            append(LVCat(make([]byte, sidSize), ya, nil), 0),
		"Länge zu groß":   append(LVCat(make([]byte, sidSize), ya), 5, 1),
		"überlange Länge": append([]byte{0x90, 0x00}, make([]byte, sidSize)...),
		"altes Format":    append(make([]byte, 16), ya...),
	} {
		if _, _, err := Exchange([]byte("123456"), nil, m, nil); err != ErrInvalid {
			t.Fatalf("%s: B nahm %x an (%v)", name, m, err)
		}
	}
	if _, err := st.Finish(append(LVCat(ya, nil), 0)); err != ErrInvalid {
		t.Fatalf("A nahm eine Antwort mit Rest an: %v", err)
	}
}

// Gleicher Code, CI und AD: gleicher Schlüssel. Ein anderer Code, eine andere CI oder eine veränderte AD in der
// Leitung: verschiedene Schlüssel auf beiden Seiten.
func TestKeysAgreeOnlyWithSameInputs(t *testing.T) {
	run := func(prsA, prsB, ciA, ciB []byte, tamper func([]byte) []byte) (a, b []byte) {
		t.Helper()
		msgA, st, err := Start(prsA, ciA, []byte("a"))
		if err != nil {
			t.Fatal(err)
		}
		if tamper != nil {
			msgA = tamper(msgA)
		}
		msgB, kb, err := Exchange(prsB, ciB, msgA, []byte("b"))
		if err != nil {
			t.Fatal(err)
		}
		ka, err := st.Finish(msgB)
		if err != nil {
			t.Fatal(err)
		}
		return ka, kb
	}
	if a, b := run([]byte("123456"), []byte("123456"), []byte("ci"), []byte("ci"), nil); !bytes.Equal(a, b) || len(a) != 64 {
		t.Fatal("gleiche Eingaben, verschiedene Schlüssel")
	}
	if a, b := run([]byte("123456"), []byte("123457"), []byte("ci"), []byte("ci"), nil); bytes.Equal(a, b) {
		t.Fatal("falscher Code ergab denselben Schlüssel")
	}
	if a, b := run([]byte("123456"), []byte("123456"), []byte("ci"), []byte("cj"), nil); bytes.Equal(a, b) {
		t.Fatal("andere CI ergab denselben Schlüssel")
	}
	ad := func(m []byte) []byte { c := append([]byte(nil), m...); c[len(c)-1] ^= 1; return c }
	if a, b := run([]byte("123456"), []byte("123456"), []byte("ci"), []byte("ci"), ad); bytes.Equal(a, b) {
		t.Fatal("veränderte AD ergab denselben Schlüssel")
	}
}

func TestSampleScalarBelowOrderAndNonZero(t *testing.T) {
	// Lauter 0xff wird auf 252 Bit gekürzt; lauter Nullen wird verworfen und neu gezogen.
	r := bytes.NewReader(append(make([]byte, 32), bytes.Repeat([]byte{0xff}, 32)...))
	s, err := SampleScalar(r)
	if err != nil {
		t.Fatal(err)
	}
	b := s.Bytes()
	if b[31] != 0x0f || s.Equal(ristretto255.NewScalar()) == 1 {
		t.Fatalf("Skalar %x", b)
	}
	if _, err := SampleScalar(rand.Reader); err != nil {
		t.Fatal(err)
	}
}

// Fremde Bytes in Exchange und Finish führen nie zu einem Absturz.
func FuzzExchange(f *testing.F) {
	msgA, _, _ := Start([]byte("123456"), []byte("ci"), nil)
	f.Add(msgA)
	f.Add([]byte{})
	f.Add(LVCat(make([]byte, sidSize), make([]byte, 32), nil))
	f.Fuzz(func(t *testing.T, m []byte) {
		msgB, isk, err := Exchange([]byte("123456"), []byte("ci"), m, nil)
		if err == nil && (len(isk) != 64 || len(msgB) == 0) {
			t.Fatalf("Ergebnis ohne Fehler, aber unvollständig")
		}
		_, st, _ := Start([]byte("123456"), []byte("ci"), nil)
		st.Finish(m)
	})
}

// splitLV liest genau, was LVCat schreibt, und weist überlange, zu lange und abgeschnittene Längen ab.
func TestSplitLVReadsWhatLVCatWrites(t *testing.T) {
	for _, n := range []int{0, 1, 127, 128, 300, 16383, 16384, 70000} {
		b := LVCat(make([]byte, n), []byte("x"))
		f, ok := splitLV(b, 2)
		if !ok || len(f[0]) != n || string(f[1]) != "x" {
			t.Fatalf("Länge %d: ok=%v", n, ok)
		}
	}
	for name, b := range map[string][]byte{
		"überlang 1":       {0x80, 0x00},
		"überlang 2":       {0x81, 0x80, 0x00, 1},
		"vier Längenbytes": {0x80, 0x80, 0x80, 0x01},
		"eins zu lang":     {0x02, 0x01},
		"ohne Ende":        {0x80},
		"Feld fehlt":       {},
		"Länge über Rest":  {0x05, 1, 2, 3},
		"zwei statt einem": {0x01, 0x01, 0x00},
	} {
		if _, ok := splitLV(b, 1); ok {
			t.Fatalf("%s: %x angenommen", name, b)
		}
	}
	if f, ok := splitLV([]byte{0x81, 0x01, 0}, 1); ok {
		t.Fatalf("129 Bytes angekündigt, 1 da: %v", f)
	}
	if n, used, ok := leb128([]byte{0xff, 0xff, 0x7f}); !ok || used != 3 || n != 1<<21-1 {
		t.Fatalf("größte Länge mit drei Bytes: n=%d used=%d ok=%v", n, used, ok)
	}
	if n, used, ok := leb128([]byte{0x80, 0x01}); !ok || used != 2 || n != 128 {
		t.Fatalf("128: n=%d used=%d ok=%v", n, used, ok)
	}
}

// Jede einzelne Abweichung im Aufbau von msgA wird abgewiesen, auch bei sonst gültigen Feldern.
func TestEachMsgAFieldChecked(t *testing.T) {
	g := CalculateGenerator([]byte("123456"), nil, make([]byte, sidSize))
	ya := ScalarMult(scalar(t, vYa), g)
	for name, m := range map[string][]byte{
		"sid zu lang": LVCat(make([]byte, 17), ya, nil),
		"Ya zu lang":  LVCat(make([]byte, sidSize), append(ya, 0), nil),
		"AD fehlt":    LVCat(make([]byte, sidSize), ya),
	} {
		if _, _, err := Exchange([]byte("123456"), nil, m, nil); err != ErrInvalid {
			t.Fatalf("%s: angenommen (%v)", name, err)
		}
	}
	if _, _, err := Exchange([]byte("123456"), nil, LVCat(make([]byte, sidSize), ya, nil), make([]byte, maxFieldN)); err != ErrInvalid {
		t.Fatal("zu lange ADb angenommen")
	}
}
