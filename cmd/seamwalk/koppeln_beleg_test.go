package main

// Koppeln ohne fremde Fingerabdrücke und ohne Code in der Befehlszeile (Sicherheitsaudit 2026-12-20, S11, S12).

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
)

// S12: Wer den Code kennt, aber nicht den Schlüssel zu einem Fingerabdruck hat, kann diesen Fingerabdruck nicht
// eintragen lassen: weder unter neuem Namen (verschöbe den Eintrag von rechner-c), noch unter dem Namen rechner-c
// (änderte dessen Seite und Adresse), noch in kaputter Form (nur eine Seite hätte gespeichert). Der wartende Rechner
// lehnt ab, speichert nichts, und der Code gilt weiter.
func TestPairingRefusesFingerprintWithoutKey(t *testing.T) {
	const code = "481207"
	for name, h := range map[string]pairing.Hello{
		"neuer Name":        {Name: "gast", Fingerprint: fpx("cc"), Port: 9, Side: string(trust.Top), Seat: true},
		"Name des Nachbarn": {Name: "rechner-c", Fingerprint: fpx("cc"), Port: 9, Side: string(trust.Bottom)},
		"kaputt":            {Name: "gast", Fingerprint: "xx", Port: 9, Side: string(trust.Top)},
	} {
		t.Run(name, func(t *testing.T) {
			st := trust.Memory()
			c := trust.Peer{Name: "rechner-c", Fingerprint: fpx("cc"), Addr: "192.0.2.3", Port: 4243,
				Side: trust.Left, SideThere: trust.Bottom, SideSet: 1}
			if err := st.Add(c); err != nil {
				t.Fatal(err)
			}
			e := &env{cfg: config.Default("rechner-a"), store: st}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := pairing.NewSessionWithCode(code, nil)
			done := make(chan error, 1)
			go func() {
				self := pairing.Hello{Name: "rechner-a", Fingerprint: fpx("aa"), Port: 4243}
				res, err := pairing.ServeCheck(ctx, ln, s, self, pairCheck(e, false), nil)
				if err == nil {
					side, _ := trust.ParseSide(res.Peer.Side)
					err = storePeer(e, node.PeerFromPairing(res.Peer, res.RemoteAddr, side.Opposite()), false)
				}
				done <- err
			}()
			_, jerr := pairing.JoinCheck(context.Background(), ln.Addr().String(), code, h, nil)
			var rj *pairing.Rejected
			if !errors.As(jerr, &rj) {
				t.Fatalf("Beitretender: %v", jerr)
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("wartender Rechner: %v", err)
			}
			if got, ok := st.Get("rechner-c"); !ok || got != c {
				t.Fatalf("Eintrag von rechner-c verändert: %+v (da=%v)", got, ok)
			}
			if _, ok := st.Get("gast"); ok {
				t.Fatal("gast gespeichert")
			}
			if s.State() != pairing.Waiting {
				t.Fatalf("Code verbraucht: %v", s.State())
			}
		})
	}
}

// S11: Der Code steht nie in der Befehlszeile (/proc/<pid>/cmdline liest jedes Konto). `--code` bricht sofort mit
// einem Hinweis auf die Abfrage und die Standardeingabe ab, bevor es irgendwen anspricht.
func TestPairRefusesCodeOnCommandLine(t *testing.T) {
	t.Setenv("SEAMWALK_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	err := cmdPair(context.Background(), []string{"127.0.0.1:1", "--code", "481207"})
	if err == nil || !strings.Contains(err.Error(), "--code gibt es nicht mehr") || !strings.Contains(err.Error(), "Standardeingabe") {
		t.Fatalf("--code: %v", err)
	}
}
