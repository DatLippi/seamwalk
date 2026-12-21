package identity

// Fuzz-Ziel für cert.pem und key.pem aus beliebigen Bytes (beschädigt, von Hand ersetzt, falscher Schlüssel). Ohne
// -fuzz läuft es nur mit dem Saat-Korpus. Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzLoad$' -fuzztime 10m ./internal/identity/

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzLoad: Load übersteht beliebige Bytes. Lädt es, passt der Schlüssel zum Zertifikat (sonst ginge kein Handshake)
// und der Fingerabdruck ist der des ersten Zertifikats in gültiger Schreibweise.
func FuzzLoad(f *testing.F) {
	certA, keyA, err := Generate("rechner-a")
	if err != nil {
		f.Fatal(err)
	}
	_, keyB, err := Generate("rechner-b")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(certA, keyA)
	f.Add(certA, keyB) // Schlüssel passt nicht
	f.Add(append(append([]byte{}, certA...), certA...), keyA)
	f.Add(keyA, certA)
	f.Add([]byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), keyA)
	f.Add([]byte{}, []byte{})
	f.Fuzz(func(t *testing.T, certPEM, keyPEM []byte) {
		dir := t.TempDir()
		cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
		if err := os.WriteFile(cp, certPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kp, keyPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		id, err := Load(cp, kp)
		if err != nil {
			if id != nil {
				t.Fatal("Identität trotz Fehler")
			}
			return
		}
		if len(id.Cert.Certificate) == 0 || id.Cert.PrivateKey == nil {
			t.Fatal("Identität ohne Zertifikat oder Schlüssel")
		}
		if id.Fingerprint != Fingerprint(id.Cert.Certificate[0]) || !ValidFingerprint(id.Fingerprint) {
			t.Fatalf("Fingerabdruck %q", id.Fingerprint)
		}
	})
}

// FuzzValidFingerprint: Was ValidFingerprint annimmt, hat genau die Form, die Fingerprint schreibt.
func FuzzValidFingerprint(f *testing.F) {
	f.Add(Fingerprint([]byte("x")))
	f.Add("AB" + Fingerprint([]byte("x"))[2:])
	f.Add("")
	f.Add("+a:" + Fingerprint([]byte("x"))[3:])
	f.Fuzz(func(t *testing.T, fp string) {
		if !ValidFingerprint(fp) {
			return
		}
		if len(fp) != 32*3-1 {
			t.Fatalf("%q hat %d Zeichen", fp, len(fp))
		}
		for i, c := range fp {
			if i%3 == 2 {
				if c != ':' {
					t.Fatalf("%q: Trenner an %d", fp, i)
				}
			} else if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
				t.Fatalf("%q: Zeichen %q an %d", fp, c, i)
			}
		}
	})
}
