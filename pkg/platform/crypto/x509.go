package crypto

import (
	"crypto/ed25519"
	crand "crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// CertMetadata is parsed directly from an X.509 PEM certificate via Go stdlib crypto/x509 (LiveOps 03.5).
type CertMetadata struct {
	SubjectCN     string    `json:"subject_cn"`
	IssuerCN      string    `json:"issuer_cn"`
	SerialHex     string    `json:"serial_hex"`
	NotBefore     time.Time `json:"not_before"`
	NotAfter      time.Time `json:"not_after"`
	DNSNames      []string  `json:"dns_names"`
	DaysRemaining int       `json:"days_remaining"`
	SHA256Thumb   string    `json:"sha256_thumbprint"`
}

// ParseCertMetadata decodes the first CERTIFICATE PEM block and extracts verified X.509 fields.
func ParseCertMetadata(pemBytes []byte, now time.Time) (*CertMetadata, error) {
	rest := pemBytes
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			return nil, errors.New("未找到有效的 X.509 CERTIFICATE PEM 区块")
		}
		if blk.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析 X.509 证书失败: %w", err)
		}
		cn := cert.Subject.CommonName
		if cn == "" && len(cert.DNSNames) > 0 {
			cn = cert.DNSNames[0]
		}
		days := int(cert.NotAfter.Sub(now).Hours() / 24)
		dns := append([]string(nil), cert.DNSNames...)
		return &CertMetadata{
			SubjectCN:     cn,
			IssuerCN:      cert.Issuer.CommonName,
			SerialHex:     strings.ToUpper(hex.EncodeToString(cert.SerialNumber.Bytes())),
			NotBefore:     cert.NotBefore.UTC(),
			NotAfter:      cert.NotAfter.UTC(),
			DNSNames:      dns,
			DaysRemaining: days,
			SHA256Thumb:   SHA256Hex(cert.Raw),
		}, nil
	}
}

// VerifyBytesWithPubKey verifies a base64url Ed25519 signature using a base64url public key (for zero-trust Agents).
func VerifyBytesWithPubKey(pubBase64 string, payload []byte, sigBase64 string) bool {
	pubRaw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(pubBase64))
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		return false
	}
	sigRaw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(sigBase64))
	if err != nil || len(sigRaw) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pubRaw), payload, sigRaw)
}

// GenerateSelfSignedCertPEM generates a valid Ed25519 self-signed X.509 certificate PEM for bootstrapping and testing.
func GenerateSelfSignedCertPEM(commonName string, dnsNames []string, validDays int) ([]byte, error) {
	if validDays <= 0 {
		validDays = 365
	}
	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		return nil, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := crand.Int(crand.Reader, serialLimit)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   commonName,
			Organization: []string{"LiveOps Enterprise Platform"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(time.Duration(validDays) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:              dnsNames,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(crand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}
