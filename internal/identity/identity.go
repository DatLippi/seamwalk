// Package identity verwaltet das eigene Zertifikat eines Rechners und berechnet Fingerabdrücke.
//
// Jeder Rechner hat ein selbst signiertes ECDSA-P-256-Zertifikat. Vertrauen entsteht nicht über eine
// Zertifizierungsstelle, sondern über die Kopplung: Dort tauschen zwei Rechner ihre Fingerabdrücke aus.
// Ein Fingerabdruck ist SHA-256 über das DER-Zertifikat, hexadezimal in Kleinbuchstaben mit Doppelpunkten.
package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Identity ist das eigene Zertifikat samt Schlüssel.
type Identity struct {
	Cert        tls.Certificate
	Fingerprint string
}

// Fingerprint liefert SHA-256 über das DER-Zertifikat als "ab:cd:…".
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	h := hex.EncodeToString(sum[:])
	var b strings.Builder
	for i := 0; i < len(h); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(h[i : i+2])
	}
	return b.String()
}

// ValidFingerprint prüft die Schreibweise eines Fingerabdrucks (32 Bytes, Kleinbuchstaben, Doppelpunkte).
func ValidFingerprint(fp string) bool {
	parts := strings.Split(fp, ":")
	if len(parts) != 32 {
		return false
	}
	for _, p := range parts {
		if len(p) != 2 || strings.ToLower(p) != p {
			return false
		}
		if _, err := hex.DecodeString(p); err != nil {
			return false
		}
	}
	return true
}

// LoadOrCreate lädt cert.pem und key.pem aus dir oder legt beide neu an. Mehrere Prozesse (Dienst, Oberfläche,
// Leiste, ein Befehl) starten oft gleichzeitig: Unter einer Dateisperre legt nur der erste das Paar an, die anderen
// warten und laden es. Beide Dateien entstehen erst unter einem Zwischennamen und werden dann umbenannt, das
// Zertifikat zuletzt; wer cert.pem sieht, findet also immer den passenden Schlüssel.
func LoadOrCreate(dir, name string) (*Identity, error) {
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if _, err := os.Stat(certPath); err == nil {
		return Load(certPath, keyPath)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lk, err := os.OpenFile(filepath.Join(dir, "identitaet.sperre"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer lk.Close()
	if err := syscall.Flock(int(lk.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	defer syscall.Flock(int(lk.Fd()), syscall.LOCK_UN)
	if _, err := os.Stat(certPath); err == nil { // ein anderer Prozess war schneller
		return Load(certPath, keyPath)
	}
	certPEM, keyPEM, err := Generate(name)
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(keyPath, keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := writeAtomic(certPath, certPEM, 0o644); err != nil {
		return nil, err
	}
	return Load(certPath, keyPath)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".neu"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load liest ein vorhandenes Schlüsselpaar.
func Load(certPath, keyPath string) (*Identity, error) {
	c, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("Zertifikat laden: %w", err)
	}
	return &Identity{Cert: c, Fingerprint: Fingerprint(c.Certificate[0])}, nil
}

// Generate erzeugt ein selbst signiertes Zertifikat, zehn Jahre gültig.
func Generate(name string) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "seamwalk"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), nil
}
