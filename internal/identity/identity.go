// Package identity manages a machine's own certificate and computes fingerprints.
//
// Every machine has a self-signed ECDSA P-256 certificate. Trust does not come from a certificate authority but from
// pairing: there two machines exchange their fingerprints. A fingerprint is SHA-256 over the DER certificate, in
// lowercase hexadecimal with colons.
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

// Identity is the own certificate together with its key.
type Identity struct {
	Cert        tls.Certificate
	Fingerprint string
}

// Fingerprint returns SHA-256 over the DER certificate as "ab:cd:…".
func Fingerprint(certDER []byte) string {
	sum := sha256.Sum256(certDER)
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

// ValidFingerprint checks the spelling of a fingerprint (32 bytes, lowercase, colons).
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

// LoadOrCreate loads cert.pem and key.pem from dir or creates both anew. Several processes (service, interface,
// bar, a command) often start at the same time: under a file lock only the first one creates the pair, the others
// wait and load it. Both files are first written under a temporary name and then renamed, the certificate last;
// whoever sees cert.pem therefore always finds the matching key.
func LoadOrCreate(dir, name string) (*Identity, error) {
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if _, err := os.Stat(certPath); err == nil {
		return Load(certPath, keyPath)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lk, err := os.OpenFile(filepath.Join(dir, "identity.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer lk.Close()
	if err := syscall.Flock(int(lk.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	defer syscall.Flock(int(lk.Fd()), syscall.LOCK_UN)
	if _, err := os.Stat(certPath); err == nil { // another process was faster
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
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads an existing key pair.
func Load(certPath, keyPath string) (*Identity, error) {
	c, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("load certificate: %w", err)
	}
	return &Identity{Cert: c, Fingerprint: Fingerprint(c.Certificate[0])}, nil
}

// Generate creates a self-signed certificate, valid for ten years.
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
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), nil
}
