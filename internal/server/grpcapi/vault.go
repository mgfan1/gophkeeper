package grpcapi

import (
	"context"
	"fmt"
	"iter"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

var itemTypes = map[pb.ItemType]domain.ItemType{
	pb.ItemType_ITEM_TYPE_LOGIN: domain.ItemLogin,
	pb.ItemType_ITEM_TYPE_TEXT:  domain.ItemText,
	pb.ItemType_ITEM_TYPE_FILE:  domain.ItemFile,
	pb.ItemType_ITEM_TYPE_CARD:  domain.ItemCard,
	pb.ItemType_ITEM_TYPE_OTP:   domain.ItemOTP,
}

// VaultService - сценарии работы с записями, которые вызывает сервер Vault.
type VaultService interface {
	// CreateItem сохраняет новую запись и возвращает её версию.
	CreateItem(ctx context.Context, id domain.ItemID, typ domain.ItemType, data []byte) (int64, error)
	// UpdateItem заменяет данные записи версии expected и возвращает новую версию.
	UpdateItem(ctx context.Context, id domain.ItemID, expected int64, data []byte) (int64, error)
	// DeleteItem удаляет запись версии expected.
	DeleteItem(ctx context.Context, id domain.ItemID, expected int64) error
	// GetItem возвращает запись по id.
	GetItem(ctx context.Context, id domain.ItemID) (domain.Item, error)
	// ListItems отдаёт записи от последних изменённых, тип 0 значит все типы.
	ListItems(ctx context.Context, typ domain.ItemType) iter.Seq2[domain.Item, error]
}

// VaultServer - транспорт сервиса Vault. Загрузка и скачивание файлов пока отвечают Unimplemented.
type VaultServer struct {
	pb.UnimplementedVaultServer
	service VaultService
}

// NewVaultServer создаёт транспорт сервиса Vault поверх сценариев service.
func NewVaultServer(service VaultService) *VaultServer {
	return &VaultServer{service: service}
}

// CreateItem сохраняет новую запись владельца.
func (s *VaultServer) CreateItem(ctx context.Context, req *pb.CreateItemRequest) (*pb.ItemVersion, error) {
	id, err := domain.ParseItemID(req.GetId())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	typ, ok := itemTypes[req.GetType()]
	if !ok || typ == domain.ItemFile {
		return nil, toStatus(ctx, fmt.Errorf("%w: тип записи не задан или это файл, файлы сохраняет UploadFile",
			domain.ErrInvalidArgument))
	}
	if err := checkData(req.GetData()); err != nil {
		return nil, toStatus(ctx, err)
	}
	version, err := s.service.CreateItem(ctx, id, typ, req.GetData())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return itemVersion(id, version), nil
}

// UpdateItem заменяет данные записи владельца, если версия совпала с ожидаемой.
func (s *VaultServer) UpdateItem(ctx context.Context, req *pb.UpdateItemRequest) (*pb.ItemVersion, error) {
	id, err := domain.ParseItemID(req.GetId())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	if err := checkExpected(req.HasExpectedVersion(), req.GetExpectedVersion()); err != nil {
		return nil, toStatus(ctx, err)
	}
	if err := checkData(req.GetData()); err != nil {
		return nil, toStatus(ctx, err)
	}
	version, err := s.service.UpdateItem(ctx, id, req.GetExpectedVersion(), req.GetData())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return itemVersion(id, version), nil
}

// DeleteItem удаляет запись владельца, если версия совпала с ожидаемой.
func (s *VaultServer) DeleteItem(ctx context.Context, req *pb.DeleteItemRequest) (*pb.DeleteItemResponse, error) {
	id, err := domain.ParseItemID(req.GetId())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	if err := checkExpected(req.HasExpectedVersion(), req.GetExpectedVersion()); err != nil {
		return nil, toStatus(ctx, err)
	}
	if err := s.service.DeleteItem(ctx, id, req.GetExpectedVersion()); err != nil {
		return nil, toStatus(ctx, err)
	}
	return &pb.DeleteItemResponse{}, nil
}

// GetItem возвращает запись владельца по id.
func (s *VaultServer) GetItem(ctx context.Context, req *pb.GetItemRequest) (*pb.Item, error) {
	id, err := domain.ParseItemID(req.GetId())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	item, err := s.service.GetItem(ctx, id)
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return protoItem(item), nil
}

// ListItems отдаёт записи владельца по одной в сообщении.
func (s *VaultServer) ListItems(req *pb.ListItemsRequest, stream grpc.ServerStreamingServer[pb.Item]) error {
	ctx := stream.Context()
	var typ domain.ItemType
	if req.GetType() != pb.ItemType_ITEM_TYPE_UNSPECIFIED {
		var ok bool
		if typ, ok = itemTypes[req.GetType()]; !ok {
			return toStatus(ctx, fmt.Errorf("%w: неизвестный тип записи %d", domain.ErrInvalidArgument, req.GetType()))
		}
	}
	for item, err := range s.service.ListItems(ctx, typ) {
		if err != nil {
			return toStatus(ctx, err)
		}
		if err := stream.Send(protoItem(item)); err != nil {
			return err
		}
	}
	return nil
}

func checkData(data []byte) error {
	if len(data) == 0 || len(data) > domain.MaxItemData {
		return fmt.Errorf("%w: данные записи должны быть от 1 до %d байт", domain.ErrInvalidArgument, domain.MaxItemData)
	}
	return nil
}

func checkExpected(has bool, version int64) error {
	if !has || version < 1 {
		return fmt.Errorf("%w: нужна ожидаемая версия записи не меньше 1", domain.ErrInvalidArgument)
	}
	return nil
}

func itemVersion(id domain.ItemID, version int64) *pb.ItemVersion {
	return pb.ItemVersion_builder{Id: string(id), Version: version}.Build()
}

func protoItem(item domain.Item) *pb.Item {
	return pb.Item_builder{
		Id:        string(item.ID),
		Type:      pb.ItemType(item.Type),
		Data:      item.Data,
		Version:   item.Version,
		UpdatedAt: timestamppb.New(item.UpdatedAt),
		FileSize:  item.FileSize,
	}.Build()
}
