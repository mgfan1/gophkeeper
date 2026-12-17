package certgen

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"
)

// DefaultValidity - срок действия сертификатов, если он не задан.
const DefaultValidity = 365 * 24 * time.Hour

// Bundle - выпущенные сертификат CA, сертификат сервера и ключ сервера в PEM.
type Bundle struct {
	// CACert - сертификат CA в PEM.
	CACert []byte
	// ServerCert - сертификат сервера в PEM, подписанный CA.
	ServerCert []byte
	// ServerKey - ключ сервера ECDSA P-256 в PEM.
	ServerKey []byte
}

// Issue выпускает CA и сертификат сервера для имён и IP-адресов hosts на срок DefaultValidity.
func Issue(hosts []string) (*Bundle, error) {
	return IssueValid(hosts, DefaultValidity)
}

// IssueValid выпускает CA и сертификат сервера для имён и IP-адресов hosts на срок validity.
func IssueValid(hosts []string, validity time.Duration) (*Bundle, error) {
	if len(hosts) == 0 {
		return nil, errors.New("certgen: не заданы имена сервера")
	}
	if validity <= 0 {
		return nil, errors.New("certgen: срок действия должен быть положительным")
	}
	now := time.Now()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("certgen: ключ CA: %w", err)
	}
	caTemplate := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "GophKeeper CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(validity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	if caTemplate.SerialNumber, err = serialNumber(); err != nil {
		return nil, err
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("certgen: сертификат CA: %w", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, fmt.Errorf("certgen: сертификат CA: %w", err)
	}

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("certgen: ключ сервера: %w", err)
	}
	serverTemplate := &x509.Certificate{
		Subject:     pkix.Name{CommonName: hosts[0]},
		NotBefore:   now.Add(-time.Hour),
		NotAfter:    now.Add(validity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			serverTemplate.IPAddresses = append(serverTemplate.IPAddresses, ip)
		} else {
			serverTemplate.DNSNames = append(serverTemplate.DNSNames, host)
		}
	}
	if serverTemplate.SerialNumber, err = serialNumber(); err != nil {
		return nil, err
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("certgen: сертификат сервера: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(serverKey)
	if err != nil {
		return nil, fmt.Errorf("certgen: ключ сервера: %w", err)
	}

	return &Bundle{
		CACert:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		ServerCert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER}),
		ServerKey:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

// ServerCertificate собирает tls.Certificate сервера из PEM.
func (b *Bundle) ServerCertificate() (tls.Certificate, error) {
	return tls.X509KeyPair(b.ServerCert, b.ServerKey)
}

// CertPool возвращает пул корней с одним сертификатом CA.
func (b *Bundle) CertPool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(b.CACert)
	return pool
}

func serialNumber() (*big.Int, error) {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("certgen: серийный номер: %w", err)
	}
	return n, nil
}
