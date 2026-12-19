package client

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
)

// Endpoint - цель соединения gRPC и настройки TLS для адреса сервера.
type Endpoint struct {
	// Target - цель для grpc.NewClient, адрес разрешает net.Dialer.
	Target string
	// TLS - настройки TLS клиента, проверка сертификата сервера всегда включена.
	TLS *tls.Config
}

// NewEndpoint проверяет адрес host:port и собирает TLS с корнями из файла caFile, пустой путь значит системные корни.
func NewEndpoint(addr, caFile string) (Endpoint, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return Endpoint{}, fmt.Errorf("адрес сервера %q: нужен вид host:port: %w", addr, err)
	}
	if host == "" || port == "" {
		return Endpoint{}, fmt.Errorf("адрес сервера %q: нужен вид host:port", addr)
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
	}
	if caFile != "" {
		if cfg.RootCAs, err = loadRoots(caFile); err != nil {
			return Endpoint{}, err
		}
	}
	return Endpoint{Target: "passthrough:///" + addr, TLS: cfg}, nil
}

func loadRoots(caFile string) (*x509.CertPool, error) {
	data, err := os.ReadFile(caFile) //nolint:gosec // путь к CA задаёт владелец клиента
	if err != nil {
		return nil, fmt.Errorf("-ca: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, errors.New("-ca: в файле " + caFile + " нет сертификатов PEM")
	}
	return pool, nil
}
