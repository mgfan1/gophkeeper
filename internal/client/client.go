package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"

	"github.com/mgfan1/gophkeeper/internal/account"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	maxRecvMsgSize = 1 << 20
	maxSealedSize  = 64 << 10

	retryConfig = `{"methodConfig": [{
		"name": [
			{"service": "gophkeeper.v1.Auth", "method": "Login"},
			{"service": "gophkeeper.v1.Vault", "method": "CreateItem"},
			{"service": "gophkeeper.v1.Vault", "method": "UpdateItem"},
			{"service": "gophkeeper.v1.Vault", "method": "GetItem"}
		],
		"retryPolicy": {
			"maxAttempts": 3,
			"initialBackoff": "0.5s",
			"maxBackoff": "2s",
			"backoffMultiplier": 2,
			"retryableStatusCodes": ["UNAVAILABLE"]
		}
	}]}`
)

var (
	// ErrRecordTooLarge - зашифрованная запись больше предела сервера.
	ErrRecordTooLarge = errors.New("запись больше 64 КиБ")

	errIdle = errors.New("стрим простаивает дольше срока")
)

// Grant - токен сессии и время, после которого он недействителен.
type Grant struct {
	// Token - токен сессии JWT.
	Token string
	// ExpiresAt - время истечения токена.
	ExpiresAt time.Time
}

// Item - запись с сервера, расшифрованная клиентом.
type Item struct {
	// ID - id записи в канонической форме UUID.
	ID string
	// Type - тип записи, пустой, если сервер прислал неизвестный тип.
	Type vault.Type
	// Version - версия записи на сервере.
	Version int64
	// UpdatedAt - время последней правки по часам сервера.
	UpdatedAt time.Time
	// Record - открытый текст записи, пустой, если Err не nil.
	Record vault.Record
	// Err - ошибка расшифровки или разбора этой записи.
	Err error
}

// Client - клиент сервера GophKeeper: TLS, токен сессии, сроки вызовов и шифрование записей до отправки.
type Client struct {
	conn    *grpc.ClientConn
	auth    pb.AuthClient
	vault   pb.VaultClient
	token   *Token
	timeout time.Duration
}

// New создаёт клиент для адреса host:port с корнями из caFile и сроком timeout на каждый вызов.
func New(addr, caFile string, timeout time.Duration, opts ...grpc.DialOption) (*Client, error) {
	if timeout <= 0 {
		return nil, errors.New("срок вызова должен быть положительным")
	}
	endpoint, err := NewEndpoint(addr, caFile)
	if err != nil {
		return nil, err
	}
	token := NewToken("")
	opts = append([]grpc.DialOption{
		grpc.WithTransportCredentials(credentials.NewTLS(endpoint.TLS)),
		grpc.WithPerRPCCredentials(token),
		grpc.WithDefaultServiceConfig(retryConfig),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxRecvMsgSize)),
	}, opts...)
	conn, err := grpc.NewClient(endpoint.Target, opts...)
	if err != nil {
		return nil, fmt.Errorf("клиент gRPC: %w", err)
	}
	return &Client{
		conn: conn, auth: pb.NewAuthClient(conn), vault: pb.NewVaultClient(conn), token: token, timeout: timeout,
	}, nil
}

// Close закрывает соединение с сервером.
func (c *Client) Close() error {
	return c.conn.Close()
}

// SetToken задаёт токен сессии для следующих вызовов Vault.
func (c *Client) SetToken(token string) {
	c.token.Set(token)
}

// Register регистрирует владельца с логином в канонической форме и ключом входа.
func (c *Client) Register(ctx context.Context, login string, authKey []byte) (Grant, error) {
	canonical, err := account.Canonical(login)
	if err != nil {
		return Grant{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.auth.Register(ctx, pb.RegisterRequest_builder{Login: canonical, AuthKey: authKey}.Build())
	if err != nil {
		return Grant{}, fromStatus(pb.Auth_Register_FullMethodName, err)
	}
	return grant(resp), nil
}

// Login входит с логином и ключом входа и возвращает новый токен.
func (c *Client) Login(ctx context.Context, login string, authKey []byte) (Grant, error) {
	canonical, err := account.Canonical(login)
	if err != nil {
		return Grant{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.auth.Login(ctx, pb.LoginRequest_builder{Login: canonical, AuthKey: authKey}.Build())
	if err != nil {
		return Grant{}, fromStatus(pb.Auth_Login_FullMethodName, err)
	}
	return grant(resp), nil
}

// CreateRecord шифрует запись с новым id и сохраняет её, id возвращается и при ошибке.
func (c *Client) CreateRecord(ctx context.Context, recordKey []byte, record vault.Record) (string, error) {
	id := vault.NewItemID()
	sealed, err := seal(recordKey, id, record)
	if err != nil {
		return id, err
	}
	typ, err := protoType(record.Type)
	if err != nil {
		return id, err
	}
	req := pb.CreateItemRequest_builder{Id: id, Type: typ, Data: sealed}.Build()
	resp, err := retryOnTimeout(ctx, c.timeout, func(ctx context.Context) (*pb.ItemVersion, error) {
		return c.vault.CreateItem(ctx, req)
	})
	if err != nil {
		return id, fromStatus(pb.Vault_CreateItem_FullMethodName, err)
	}
	if resp.GetId() != id {
		return id, ErrBadID
	}
	return id, nil
}

// UpdateRecord шифрует запись заново и заменяет её на сервере, если версия равна expected.
func (c *Client) UpdateRecord(ctx context.Context, recordKey []byte, id string, expected int64,
	record vault.Record,
) (int64, error) {
	sealed, err := seal(recordKey, id, record)
	if err != nil {
		return 0, err
	}
	req := pb.UpdateItemRequest_builder{Id: id, ExpectedVersion: proto.Int64(expected), Data: sealed}.Build()
	resp, err := retryOnTimeout(ctx, c.timeout, func(ctx context.Context) (*pb.ItemVersion, error) {
		return c.vault.UpdateItem(ctx, req)
	})
	if err != nil {
		return 0, fromStatus(pb.Vault_UpdateItem_FullMethodName, err)
	}
	if resp.GetId() != id {
		return 0, ErrBadID
	}
	return resp.GetVersion(), nil
}

// DeleteRecord удаляет запись версии expected. NotFound на повторе после таймаута считается успехом.
func (c *Client) DeleteRecord(ctx context.Context, id string, expected int64) error {
	req := pb.DeleteItemRequest_builder{Id: id, ExpectedVersion: proto.Int64(expected)}.Build()
	attempt := 0
	_, err := retryOnTimeout(ctx, c.timeout, func(ctx context.Context) (*pb.DeleteItemResponse, error) {
		attempt++
		resp, err := c.vault.DeleteItem(ctx, req)
		if attempt > 1 && err != nil && errors.Is(fromStatus("", err), ErrNotFound) {
			return &pb.DeleteItemResponse{}, nil
		}
		return resp, err
	})
	return fromStatus(pb.Vault_DeleteItem_FullMethodName, err)
}

// GetRecord получает запись по id и открывает её, при ошибке открытия id, тип и версия остаются в Item.
func (c *Client) GetRecord(ctx context.Context, recordKey []byte, id string) (Item, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.vault.GetItem(ctx, pb.GetItemRequest_builder{Id: id}.Build())
	if err != nil {
		return Item{}, fromStatus(pb.Vault_GetItem_FullMethodName, err)
	}
	if !vault.ValidItemID(resp.GetId()) {
		return Item{}, ErrBadID
	}
	if resp.GetId() != id {
		return Item{}, ErrForeignItem
	}
	item := open(recordKey, resp)
	return item, item.Err
}

// ListRecords отдаёт записи владельца, тип "" значит все, ошибка расшифровки записи лежит в Item.Err.
func (c *Client) ListRecords(ctx context.Context, recordKey []byte, typ vault.Type) iter.Seq2[Item, error] {
	return func(yield func(Item, error) bool) {
		var filter pb.ItemType
		if typ != "" {
			var err error
			if filter, err = protoType(typ); err != nil {
				yield(Item{}, err)
				return
			}
		}
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		idle := time.AfterFunc(c.timeout, func() { cancel(errIdle) })
		defer idle.Stop()

		stream, err := c.vault.ListItems(ctx, pb.ListItemsRequest_builder{Type: filter}.Build())
		for err == nil {
			var resp *pb.Item
			if resp, err = stream.Recv(); err != nil {
				break
			}
			idle.Reset(c.timeout)
			if !vault.ValidItemID(resp.GetId()) {
				yield(Item{}, ErrBadID)
				return
			}
			if !yield(open(recordKey, resp), nil) {
				return
			}
		}
		if errors.Is(err, io.EOF) {
			return
		}
		if errors.Is(context.Cause(ctx), errIdle) {
			yield(Item{}, ErrTimeout)
			return
		}
		yield(Item{}, fromStatus(pb.Vault_ListItems_FullMethodName, err))
	}
}

func retryOnTimeout[T any](ctx context.Context, timeout time.Duration, call func(context.Context) (T, error)) (T, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	resp, err := call(callCtx)
	cancel()
	if err == nil || !errors.Is(fromStatus("", err), ErrTimeout) || ctx.Err() != nil {
		return resp, err
	}

	callCtx, cancel = context.WithTimeout(ctx, timeout)
	defer cancel()
	retried, retryErr := call(callCtx)
	if errors.Is(fromStatus("", retryErr), ErrSessionInvalid) {
		return resp, err
	}
	return retried, retryErr
}

func seal(recordKey []byte, id string, record vault.Record) ([]byte, error) {
	plaintext, err := vault.Marshal(record)
	if err != nil {
		return nil, err
	}
	sealed, err := crypto.SealRecord(recordKey, id, string(record.Type), plaintext)
	if err != nil {
		return nil, err
	}
	if len(sealed) > maxSealedSize {
		return nil, ErrRecordTooLarge
	}
	return sealed, nil
}

func open(recordKey []byte, resp *pb.Item) Item {
	item := Item{ID: resp.GetId(), Version: resp.GetVersion(), UpdatedAt: resp.GetUpdatedAt().AsTime()}
	typ, err := vaultType(resp.GetType())
	if err != nil {
		item.Err = err
		return item
	}
	item.Type = typ
	plaintext, err := crypto.OpenRecord(recordKey, item.ID, string(typ), resp.GetData())
	if err != nil {
		item.Err = err
		return item
	}
	item.Record, item.Err = vault.Unmarshal(plaintext, typ)
	return item
}

func grant(resp *pb.TokenResponse) Grant {
	return Grant{Token: resp.GetToken(), ExpiresAt: resp.GetExpiresAt().AsTime()}
}

var protoTypes = map[vault.Type]pb.ItemType{
	vault.TypeLogin: pb.ItemType_ITEM_TYPE_LOGIN,
	vault.TypeText:  pb.ItemType_ITEM_TYPE_TEXT,
	vault.TypeCard:  pb.ItemType_ITEM_TYPE_CARD,
	vault.TypeFile:  pb.ItemType_ITEM_TYPE_FILE,
	vault.TypeOTP:   pb.ItemType_ITEM_TYPE_OTP,
}

func protoType(t vault.Type) (pb.ItemType, error) {
	typ, ok := protoTypes[t]
	if !ok {
		return 0, fmt.Errorf("неизвестный тип записи %q", t)
	}
	return typ, nil
}

func vaultType(t pb.ItemType) (vault.Type, error) {
	for vt, pt := range protoTypes {
		if pt == t {
			return vt, nil
		}
	}
	return "", fmt.Errorf("неизвестный тип записи на сервере: %d", t)
}
