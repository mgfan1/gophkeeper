package proto

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	protobuf "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	sampleID      = "3f2a9c10-5b7e-4d21-9a0c-1e2f3a4b5c6d"
	sampleLogin   = "alice"
	sampleSeconds = 1797238800
)

var (
	sampleKey  = bytes.Repeat([]byte{7}, 32)
	sampleData = []byte{1, 2, 3}
	sampleTime = time.Unix(sampleSeconds, 0).UTC()
)

type wire []byte

func (w wire) str(num protowire.Number, s string) wire {
	w = protowire.AppendTag(w, num, protowire.BytesType)
	return protowire.AppendString(w, s)
}

func (w wire) bytes(num protowire.Number, b []byte) wire {
	w = protowire.AppendTag(w, num, protowire.BytesType)
	return protowire.AppendBytes(w, b)
}

func (w wire) varint(num protowire.Number, v uint64) wire {
	w = protowire.AppendTag(w, num, protowire.VarintType)
	return protowire.AppendVarint(w, v)
}

func timestampWire() []byte {
	return wire(nil).varint(1, sampleSeconds)
}

func sampleItem() *Item {
	return Item_builder{
		Id:        sampleID,
		Type:      ItemType_ITEM_TYPE_FILE,
		Data:      sampleData,
		Version:   3,
		UpdatedAt: timestamppb.New(sampleTime),
		FileSize:  65568,
	}.Build()
}

func itemWire() []byte {
	return wire(nil).
		str(1, sampleID).
		varint(2, uint64(ItemType_ITEM_TYPE_FILE)).
		bytes(3, sampleData).
		varint(4, 3).
		bytes(5, timestampWire()).
		varint(6, 65568)
}

func sampleMessages() []struct {
	name string
	msg  protobuf.Message
	want []byte
} {
	return []struct {
		name string
		msg  protobuf.Message
		want []byte
	}{
		{
			name: "RegisterRequest",
			msg:  RegisterRequest_builder{Login: sampleLogin, AuthKey: sampleKey}.Build(),
			want: wire(nil).str(1, sampleLogin).bytes(2, sampleKey),
		},
		{
			name: "LoginRequest",
			msg:  LoginRequest_builder{Login: sampleLogin, AuthKey: sampleKey}.Build(),
			want: wire(nil).str(1, sampleLogin).bytes(2, sampleKey),
		},
		{
			name: "TokenResponse",
			msg:  TokenResponse_builder{Token: "token", ExpiresAt: timestamppb.New(sampleTime)}.Build(),
			want: wire(nil).str(1, "token").bytes(2, timestampWire()),
		},
		{
			name: "Item",
			msg:  sampleItem(),
			want: itemWire(),
		},
		{
			name: "ItemVersion",
			msg:  ItemVersion_builder{Id: sampleID, Version: 2}.Build(),
			want: wire(nil).str(1, sampleID).varint(2, 2),
		},
		{
			name: "CreateItemRequest",
			msg:  CreateItemRequest_builder{Id: sampleID, Type: ItemType_ITEM_TYPE_LOGIN, Data: sampleData}.Build(),
			want: wire(nil).str(1, sampleID).varint(2, uint64(ItemType_ITEM_TYPE_LOGIN)).bytes(3, sampleData),
		},
		{
			name: "UpdateItemRequest",
			msg:  UpdateItemRequest_builder{Id: sampleID, ExpectedVersion: protobuf.Int64(2), Data: sampleData}.Build(),
			want: wire(nil).str(1, sampleID).varint(2, 2).bytes(3, sampleData),
		},
		{
			name: "DeleteItemRequest",
			msg:  DeleteItemRequest_builder{Id: sampleID, ExpectedVersion: protobuf.Int64(2)}.Build(),
			want: wire(nil).str(1, sampleID).varint(2, 2),
		},
		{
			name: "DeleteItemResponse",
			msg:  DeleteItemResponse_builder{}.Build(),
			want: []byte{},
		},
		{
			name: "GetItemRequest",
			msg:  GetItemRequest_builder{Id: sampleID}.Build(),
			want: wire(nil).str(1, sampleID),
		},
		{
			name: "ListItemsRequest",
			msg:  ListItemsRequest_builder{Type: ItemType_ITEM_TYPE_CARD}.Build(),
			want: wire(nil).varint(1, uint64(ItemType_ITEM_TYPE_CARD)),
		},
		{
			name: "FileHeader",
			msg: FileHeader_builder{
				Id:              sampleID,
				Data:            sampleData,
				ExpectedVersion: protobuf.Int64(4),
				Size:            65568,
			}.Build(),
			want: wire(nil).str(1, sampleID).bytes(2, sampleData).varint(3, 4).varint(4, 65568),
		},
		{
			name: "UploadFileRequest с заголовком",
			msg: UploadFileRequest_builder{
				Header: FileHeader_builder{Id: sampleID, Data: sampleData, Size: 16}.Build(),
			}.Build(),
			want: wire(nil).bytes(1, wire(nil).str(1, sampleID).bytes(2, sampleData).varint(4, 16)),
		},
		{
			name: "UploadFileRequest с куском",
			msg:  UploadFileRequest_builder{Chunk: sampleData}.Build(),
			want: wire(nil).bytes(2, sampleData),
		},
		{
			name: "DownloadFileRequest",
			msg:  DownloadFileRequest_builder{Id: sampleID}.Build(),
			want: wire(nil).str(1, sampleID),
		},
		{
			name: "DownloadFileResponse с записью",
			msg:  DownloadFileResponse_builder{Header: sampleItem()}.Build(),
			want: wire(nil).bytes(1, itemWire()),
		},
		{
			name: "DownloadFileResponse с куском",
			msg:  DownloadFileResponse_builder{Chunk: sampleData}.Build(),
			want: wire(nil).bytes(2, sampleData),
		},
	}
}

func TestWireFormat(t *testing.T) {
	t.Parallel()

	for _, tt := range sampleMessages() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := protobuf.Marshal(tt.msg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)

			decoded := tt.msg.ProtoReflect().New().Interface()
			require.NoError(t, protobuf.Unmarshal(got, decoded))
			assert.True(t, protobuf.Equal(tt.msg, decoded))
		})
	}
}

func TestItemTypeValues(t *testing.T) {
	t.Parallel()

	want := map[ItemType]uint64{
		ItemType_ITEM_TYPE_LOGIN: 1,
		ItemType_ITEM_TYPE_TEXT:  2,
		ItemType_ITEM_TYPE_FILE:  3,
		ItemType_ITEM_TYPE_CARD:  4,
		ItemType_ITEM_TYPE_OTP:   5,
	}
	for typ, num := range want {
		got, err := protobuf.Marshal(ListItemsRequest_builder{Type: typ}.Build())
		require.NoError(t, err)
		assert.Equal(t, []byte(wire(nil).varint(1, num)), got, typ.String())
	}

	empty, err := protobuf.Marshal(ListItemsRequest_builder{Type: ItemType_ITEM_TYPE_UNSPECIFIED}.Build())
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestExpectedVersionPresence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		version *int64
		want    []byte
	}{
		{name: "ноль", version: protobuf.Int64(0), want: []byte{0x10, 0x00}},
		{name: "минус один", version: protobuf.Int64(-1), want: wire(nil).varint(2, ^uint64(0))},
		{name: "без поля", version: nil, want: []byte{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := protobuf.Marshal(UpdateItemRequest_builder{ExpectedVersion: tt.version}.Build())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)

			decoded := &UpdateItemRequest{}
			require.NoError(t, protobuf.Unmarshal(got, decoded))
			assert.Equal(t, tt.version != nil, decoded.HasExpectedVersion())
			if tt.version != nil {
				assert.Equal(t, *tt.version, decoded.GetExpectedVersion())
			}
		})
	}
}

func TestOneofPart(t *testing.T) {
	t.Parallel()

	upload := &UploadFileRequest{}
	require.NoError(t, protobuf.Unmarshal(wire(nil).bytes(1, wire(nil).str(1, sampleID)), upload))
	assert.Equal(t, UploadFileRequest_Header_case, upload.WhichPart())
	require.NoError(t, protobuf.Unmarshal(wire(nil).bytes(2, sampleData), upload))
	assert.Equal(t, UploadFileRequest_Chunk_case, upload.WhichPart())
	assert.NotEmpty(t, upload.WhichPart().String())
	assert.Equal(t, UploadFileRequest_Part_not_set_case, (&UploadFileRequest{}).WhichPart())

	download := &DownloadFileResponse{}
	require.NoError(t, protobuf.Unmarshal(wire(nil).bytes(1, itemWire()), download))
	assert.Equal(t, DownloadFileResponse_Header_case, download.WhichPart())
	require.NoError(t, protobuf.Unmarshal(wire(nil).bytes(2, sampleData), download))
	assert.Equal(t, DownloadFileResponse_Chunk_case, download.WhichPart())
	assert.NotEmpty(t, download.WhichPart().String())
	assert.Equal(t, DownloadFileResponse_Part_not_set_case, (&DownloadFileResponse{}).WhichPart())
}

func TestServiceDescriptors(t *testing.T) {
	t.Parallel()

	type kind struct{ clientStream, serverStream bool }
	want := map[string]kind{
		"/gophkeeper.v1.Auth/Register":      {},
		"/gophkeeper.v1.Auth/Login":         {},
		"/gophkeeper.v1.Vault/CreateItem":   {},
		"/gophkeeper.v1.Vault/UpdateItem":   {},
		"/gophkeeper.v1.Vault/DeleteItem":   {},
		"/gophkeeper.v1.Vault/GetItem":      {},
		"/gophkeeper.v1.Vault/ListItems":    {serverStream: true},
		"/gophkeeper.v1.Vault/UploadFile":   {clientStream: true},
		"/gophkeeper.v1.Vault/DownloadFile": {serverStream: true},
	}

	got := map[string]kind{}
	services := File_gophkeeper_proto.Services()
	for i := range services.Len() {
		svc := services.Get(i)
		methods := svc.Methods()
		for j := range methods.Len() {
			m := methods.Get(j)
			got["/"+string(svc.FullName())+"/"+string(m.Name())] = kind{m.IsStreamingClient(), m.IsStreamingServer()}
		}
	}

	assert.Equal(t, want, got)
	assert.Equal(t, protoreflect.FullName("gophkeeper.v1"), File_gophkeeper_proto.Package())
}
