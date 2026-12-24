package pathlab

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"time"
)

const ALPN = "quic-path-lab/1"
const ServerName = "quic-path.local"

type Certificates struct {
	Server     *tls.Config
	Client     *tls.Config
	LeafSHA256 string
	RootSHA256 string
}

// Standard Go X.509/TLS creates an ephemeral test CA and a server leaf. No private
// key or TLS secret is serialized. Clients perform normal chain/name verification.
func NewCertificates() (Certificates, error) {
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Certificates{}, err
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "QUIC Path Lab disposable CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, &rootKey.PublicKey, rootKey)
	if err != nil {
		return Certificates{}, err
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		return Certificates{}, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Certificates{}, err
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: ServerName}, DNSNames: []string{ServerName}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, rootCert, &leafKey.PublicKey, rootKey)
	if err != nil {
		return Certificates{}, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(rootCert)
	rootHash, leafHash := sha256.Sum256(rootDER), sha256.Sum256(leafDER)
	return Certificates{
		Server:     &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}, MinVersion: tls.VersionTLS13, NextProtos: []string{ALPN}},
		Client:     &tls.Config{RootCAs: roots, ServerName: ServerName, MinVersion: tls.VersionTLS13, NextProtos: []string{ALPN}},
		LeafSHA256: hex.EncodeToString(leafHash[:]), RootSHA256: hex.EncodeToString(rootHash[:]),
	}, nil
}
