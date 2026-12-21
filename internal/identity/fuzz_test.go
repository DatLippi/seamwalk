package identity

// Fuzz target for cert.pem and key.pem from arbitrary bytes (damaged, replaced by hand, wrong key). Without -fuzz it
// runs only with the seed corpus. Run it longer:
//
//	go test -run '^$' -fuzz '^FuzzLoad$' -fuzztime 10m ./internal/identity/

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzLoad: Load survives arbitrary bytes. When it loads, the key matches the certificate (otherwise no handshake
// would work) and the fingerprint is the first certificate's in valid spelling.
func FuzzLoad(f *testing.F) {
	certA, keyA, err := Generate("machine-a")
	if err != nil {
		f.Fatal(err)
	}
	_, keyB, err := Generate("machine-b")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(certA, keyA)
	f.Add(certA, keyB) // key does not match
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
				t.Fatal("identity despite an error")
			}
			return
		}
		if len(id.Cert.Certificate) == 0 || id.Cert.PrivateKey == nil {
			t.Fatal("identity without certificate or key")
		}
		if id.Fingerprint != Fingerprint(id.Cert.Certificate[0]) || !ValidFingerprint(id.Fingerprint) {
			t.Fatalf("fingerprint %q", id.Fingerprint)
		}
	})
}

// FuzzValidFingerprint: what ValidFingerprint accepts has exactly the form Fingerprint writes.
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
			t.Fatalf("%q has %d characters", fp, len(fp))
		}
		for i, c := range fp {
			if i%3 == 2 {
				if c != ':' {
					t.Fatalf("%q: separator at %d", fp, i)
				}
			} else if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
				t.Fatalf("%q: character %q at %d", fp, c, i)
			}
		}
	})
}
