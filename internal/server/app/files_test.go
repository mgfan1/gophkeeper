package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"iter"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

const testMaxFileSize = 1 << 20

func newTestFiles(t *testing.T) (*Vault, *mockFiles, *mockClock, context.Context, domain.UserID) {
	t.Helper()

	files, clock := newMockFiles(t), newMockClock(t)
	userID := domain.NewUserID()
	return NewVault(nil, files, clock, testMaxFileSize), files, clock, domain.ContextWithUserID(t.Context(), userID), userID
}

type countingSource struct {
	parts [][]byte
	reads int
}

func (s *countingSource) next() ([]byte, error) {
	if s.reads == len(s.parts) {
		s.reads++
		return nil, io.EOF
	}
	s.reads++
	return s.parts[s.reads-1], nil
}

func sizes(ns ...int) [][]byte {
	parts := make([][]byte, 0, len(ns))
	for _, n := range ns {
		parts = append(parts, bytes.Repeat([]byte{7}, n))
	}
	return parts
}

func drain(next func() ([]byte, error)) ([][]byte, error) {
	var got [][]byte
	for {
		chunk, err := next()
		if errors.Is(err, io.EOF) {
			return got, nil
		}
		if err != nil {
			return got, err
		}
		got = append(got, chunk)
	}
}

func header(size int64) domain.FileHeader {
	return domain.FileHeader{ID: testItemID, Data: []byte("meta"), Size: size}
}

func TestUploadFile(t *testing.T) {
	t.Parallel()

	v, files, clock, ctx, userID := newTestFiles(t)
	clock.EXPECT().Now().Return(testNow)
	parts := sizes(domain.MaxChunk, domain.MaxChunk, 100)
	src := &countingSource{parts: parts}
	want := domain.Item{ID: testItemID, UserID: userID, Type: domain.ItemFile, Data: []byte("meta"), UpdatedAt: testNow}
	files.EXPECT().SaveFile(mock.Anything, want, int64(2), mock.Anything).
		RunAndReturn(func(_ context.Context, _ domain.Item, _ int64, next func() ([]byte, error)) (int64, error) {
			got, err := drain(next)
			assert.Equal(t, parts, got)
			return 3, err
		})

	h := header(131204)
	h.Expected = 2
	version, err := v.UploadFile(ctx, h, src.next)

	require.NoError(t, err)
	assert.Equal(t, int64(3), version)
}

func TestUploadFileSizeLimit(t *testing.T) {
	t.Parallel()

	t.Run("больше предела до чтения кусков", func(t *testing.T) {
		t.Parallel()

		v, _, _, ctx, _ := newTestFiles(t)
		src := &countingSource{parts: sizes(16)}
		_, err := v.UploadFile(ctx, header(testMaxFileSize+1), src.next)
		require.ErrorIs(t, err, domain.ErrTooLarge)
		assert.Zero(t, src.reads)
	})

	t.Run("ровно предел", func(t *testing.T) {
		t.Parallel()

		v, files, clock, ctx, _ := newTestFiles(t)
		clock.EXPECT().Now().Return(testNow)
		files.EXPECT().SaveFile(mock.Anything, mock.Anything, int64(0), mock.Anything).Return(1, nil)
		_, err := v.UploadFile(ctx, header(testMaxFileSize), (&countingSource{}).next)
		require.NoError(t, err)
	})

	t.Run("без владельца", func(t *testing.T) {
		t.Parallel()

		v, _, _, _, _ := newTestFiles(t)
		_, err := v.UploadFile(t.Context(), header(16), (&countingSource{}).next)
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	})
}

func TestUploadFileChunkRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		size      int64
		parts     [][]byte
		wantErr   error
		wantReads int
	}{
		{name: "файл в один кусок", size: 100, parts: sizes(100), wantReads: 2},
		{name: "пустой файл", size: 16, parts: sizes(16), wantReads: 2},
		{name: "заголовок без кусков", size: 16, parts: nil, wantErr: domain.ErrInvalidArgument, wantReads: 1},
		{name: "пустой кусок", size: 16, parts: sizes(0), wantErr: domain.ErrInvalidArgument, wantReads: 1},
		{name: "кусок 15 байт", size: 16, parts: sizes(15), wantErr: domain.ErrInvalidArgument, wantReads: 1},
		{
			name: "кусок 65553 байта", size: 65553, parts: sizes(domain.MaxChunk + 1),
			wantErr: domain.ErrInvalidArgument, wantReads: 1,
		},
		{name: "кусок после короткого", size: 200, parts: sizes(100, 100), wantErr: domain.ErrInvalidArgument, wantReads: 2},
		{
			name: "кусков больше объявленного", size: domain.MaxChunk, parts: sizes(domain.MaxChunk, domain.MaxChunk, 16),
			wantErr: domain.ErrTooLarge, wantReads: 2,
		},
		{name: "кусков меньше объявленного", size: 200, parts: sizes(100), wantErr: domain.ErrInvalidArgument, wantReads: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, files, clock, ctx, _ := newTestFiles(t)
			clock.EXPECT().Now().Return(testNow)
			files.EXPECT().SaveFile(mock.Anything, mock.Anything, int64(0), mock.Anything).
				RunAndReturn(func(_ context.Context, _ domain.Item, _ int64, next func() ([]byte, error)) (int64, error) {
					_, err := drain(next)
					return 1, err
				})
			src := &countingSource{parts: tt.parts}

			_, err := v.UploadFile(ctx, header(tt.size), src.next)

			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
			assert.Equal(t, tt.wantReads, src.reads, "сколько раз прочитан источник")
		})
	}
}

func TestDownloadFile(t *testing.T) {
	t.Parallel()

	v, files, _, ctx, userID := newTestFiles(t)
	item := domain.Item{ID: testItemID, Type: domain.ItemFile}
	parts := func(yield func(domain.FilePart, error) bool) {
		_ = yield(domain.FilePart{Item: &item}, nil) && yield(domain.FilePart{Chunk: []byte("c")}, nil)
	}
	files.EXPECT().FileParts(mock.Anything, userID, testItemID).Return(iter.Seq2[domain.FilePart, error](parts))

	var got []domain.FilePart
	for part, err := range v.DownloadFile(ctx, testItemID) {
		require.NoError(t, err)
		got = append(got, part)
	}
	require.Len(t, got, 2)
	assert.Equal(t, &item, got[0].Item)

	for _, err := range v.DownloadFile(t.Context(), testItemID) {
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	}
}
