package grpcapi

import (
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

// VaultServer - транспорт сервиса Vault, пока все методы отвечают Unimplemented.
type VaultServer struct {
	pb.UnimplementedVaultServer
}

// NewVaultServer создаёт транспорт сервиса Vault.
func NewVaultServer() *VaultServer {
	return &VaultServer{}
}
