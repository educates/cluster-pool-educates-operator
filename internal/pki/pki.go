// Package pki mints the certificate authorities and certificates the
// operator gives cluster pods and their claimants. Keys are RSA 2048, which
// Docker and kubeadm both take, PEM-encoded as PKCS #8.
package pki

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"
)

const (
	keyBits = 2048

	// caValidity is how long a CA is valid: as long as kubeadm makes its
	// own, and so longer than any certificate kubeadm signs with it.
	caValidity = 10 * 365 * 24 * time.Hour
	// leafValidity is how long a certificate a CA signs is valid, far
	// longer than a cluster pod lives.
	leafValidity = 365 * 24 * time.Hour
	// clockSkew backdates every certificate, so a node whose clock is
	// behind the operator's still takes it.
	clockSkew = 5 * time.Minute
)

// KeyPair is a certificate and its private key.
type KeyPair struct {
	Certificate *x509.Certificate
	Key         crypto.Signer
}

// NewCA mints a self-signed certificate authority.
func NewCA(commonName string) (*KeyPair, error) {
	key, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return nil, fmt.Errorf("generate a CA key: %w", err)
	}
	template, err := certificateTemplate(commonName, caValidity)
	if err != nil {
		return nil, err
	}
	template.IsCA = true
	template.BasicConstraintsValid = true
	template.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature
	return sign(template, key, template, key)
}

// SignServer signs a server certificate for the given DNS names and IP
// addresses, the first DNS name as its common name.
func (ca *KeyPair) SignServer(dnsNames []string, ipAddresses []net.IP) (*KeyPair, error) {
	if len(dnsNames) == 0 {
		return nil, errors.New("a server certificate needs a DNS name")
	}
	key, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return nil, fmt.Errorf("generate a server key: %w", err)
	}
	template, err := certificateTemplate(dnsNames[0], leafValidity)
	if err != nil {
		return nil, err
	}
	template.BasicConstraintsValid = true
	template.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	template.DNSNames = dnsNames
	template.IPAddresses = ipAddresses
	return sign(template, key, ca.Certificate, ca.Key)
}

// SignClient signs a client certificate for a common name and the given
// organizations, which Kubernetes takes as a user and their groups.
func (ca *KeyPair) SignClient(commonName string, organizations []string) (*KeyPair, error) {
	key, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return nil, fmt.Errorf("generate a client key: %w", err)
	}
	template, err := certificateTemplate(commonName, leafValidity)
	if err != nil {
		return nil, err
	}
	template.Subject.Organization = organizations
	template.BasicConstraintsValid = true
	template.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	return sign(template, key, ca.Certificate, ca.Key)
}

// CertificatePEM returns the certificate, PEM-encoded.
func (kp *KeyPair) CertificatePEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: kp.Certificate.Raw})
}

// KeyPEM returns the private key, PEM-encoded as PKCS #8.
func (kp *KeyPair) KeyPEM() ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(kp.Key)
	if err != nil {
		return nil, fmt.Errorf("encode a private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ParseKeyPair parses a PEM certificate and its PEM PKCS #8 private key.
func ParseKeyPair(certPEM, keyPEM []byte) (*KeyPair, error) {
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, errors.New("no PEM certificate")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse a certificate: %w", err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil || keyBlock.Type != "PRIVATE KEY" {
		return nil, errors.New("no PEM PKCS #8 private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse a private key: %w", err)
	}
	key, ok := parsed.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("a %T private key cannot sign", parsed)
	}
	return &KeyPair{Certificate: cert, Key: key}, nil
}

// certificateTemplate returns a certificate template with a random serial
// number, valid from a little before now for the given time.
func certificateTemplate(commonName string, validity time.Duration) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate a serial number: %w", err)
	}
	now := time.Now()
	return &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    now.Add(-clockSkew),
		NotAfter:     now.Add(validity),
	}, nil
}

// sign signs a certificate template for a key, with a parent certificate
// and its key.
func sign(template *x509.Certificate, key crypto.Signer, parent *x509.Certificate, parentKey crypto.Signer) (*KeyPair, error) {
	der, err := x509.CreateCertificate(rand.Reader, template, parent, key.Public(), parentKey)
	if err != nil {
		return nil, fmt.Errorf("sign a certificate for %s: %w", template.Subject.CommonName, err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse the certificate for %s: %w", template.Subject.CommonName, err)
	}
	return &KeyPair{Certificate: cert, Key: key}, nil
}
