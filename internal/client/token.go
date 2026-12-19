package client

import (
	"context"
	"strings"
	"sync"

	"google.golang.org/grpc/credentials"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

var publicServices = []string{
	"/" + pb.Auth_ServiceDesc.ServiceName + "/",
	"/" + healthpb.Health_ServiceDesc.ServiceName + "/",
}

// Token - учётные данные токена сессии, подключаются опцией соединения grpc.WithPerRPCCredentials.
type Token struct {
	mu    sync.RWMutex
	value string
}

// NewToken создаёт учётные данные с токеном value, пустой токен в вызовы не уходит.
func NewToken(value string) *Token {
	return &Token{value: value}
}

// Set заменяет токен, следующие вызовы того же соединения уходят с новым токеном.
func (t *Token) Set(value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.value = value
}

// GetRequestMetadata добавляет authorization в вызовы всех сервисов, кроме Auth и проверки здоровья.
func (t *Token) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	info, _ := credentials.RequestInfoFromContext(ctx)
	for _, prefix := range publicServices {
		if strings.HasPrefix(info.Method, prefix) {
			return nil, nil
		}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.value == "" {
		return nil, nil
	}
	return map[string]string{"authorization": "Bearer " + t.value}, nil
}

// RequireTransportSecurity запрещает токен без TLS, поэтому клиент без TLS не создаётся.
func (t *Token) RequireTransportSecurity() bool {
	return true
}
