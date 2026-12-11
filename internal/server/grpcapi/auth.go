package grpcapi

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mgfan1/gophkeeper/internal/account"
	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const authKeyLen = 32

// AuthService - сценарии регистрации и входа, которые вызывает сервер Auth.
type AuthService interface {
	// Register создаёт пользователя и выдаёт ему токен.
	Register(ctx context.Context, login string, key []byte) (domain.Token, error)
	// Login проверяет ключ входа и выдаёт новый токен.
	Login(ctx context.Context, login string, key []byte) (domain.Token, error)
}

// AuthServer - транспорт сервиса Auth.
type AuthServer struct {
	pb.UnimplementedAuthServer
	service AuthService
}

// NewAuthServer создаёт транспорт сервиса Auth поверх сценариев service.
func NewAuthServer(service AuthService) *AuthServer {
	return &AuthServer{service: service}
}

// Register регистрирует владельца и выдаёт токен.
func (s *AuthServer) Register(ctx context.Context, req *pb.RegisterRequest) (*pb.TokenResponse, error) {
	login, err := checkCredentials(req.GetLogin(), req.GetAuthKey())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	token, err := s.service.Register(ctx, login, req.GetAuthKey())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return tokenResponse(token), nil
}

// Login проверяет ключ входа владельца и выдаёт новый токен.
func (s *AuthServer) Login(ctx context.Context, req *pb.LoginRequest) (*pb.TokenResponse, error) {
	login, err := checkCredentials(req.GetLogin(), req.GetAuthKey())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	token, err := s.service.Login(ctx, login, req.GetAuthKey())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return tokenResponse(token), nil
}

func checkCredentials(login string, key []byte) (string, error) {
	canonical, err := account.Canonical(login)
	if err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrInvalidArgument, err)
	}
	if len(key) != authKeyLen {
		return "", fmt.Errorf("%w: ключ входа должен быть ровно %d байта", domain.ErrInvalidArgument, authKeyLen)
	}
	return canonical, nil
}

func tokenResponse(token domain.Token) *pb.TokenResponse {
	return pb.TokenResponse_builder{
		Token:     token.Value,
		ExpiresAt: timestamppb.New(token.ExpiresAt),
	}.Build()
}
