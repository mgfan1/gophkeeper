package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const filePassword = "correct horse 1"

func newDevice(t *testing.T, srv testServer) device {
	t.Helper()

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(caFile, srv.bundle.CACert, 0o600))
	d := device{t: t, home: t.TempDir(), server: srv.addr, ca: caFile}
	d.ok(filePassword+"\n"+filePassword+"\n", "register", "-login", randomLogin(t))
	return d
}

func writeContent(t *testing.T, dir, name string, n int) (string, []byte) {
	t.Helper()

	content := make([]byte, n)
	_, err := rand.Read(content)
	require.NoError(t, err)
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, content, 0o600))
	return path, content
}

func requireDownload(t *testing.T, d device, id string, want []byte) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "copy.bin")
	d.ok(filePassword+"\n", "download", id, "-out", out)
	got, err := os.ReadFile(filepath.Clean(out))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(want, got), "скачанный файл не совпал с загруженным")
}

func TestFilesEndToEnd(t *testing.T) {
	srv := launch(t, pgtest.DSN(t))
	d := newDevice(t, srv)
	dir := t.TempDir()

	report, content := writeContent(t, dir, "report.pdf", 200<<10)
	id := strings.TrimSpace(d.ok(filePassword+"\n", "add", "file", "-name", "отчёт", "-path", report))
	requireDownload(t, d, id, content)
	shown := d.ok(filePassword+"\n", "show", id)
	assert.Contains(t, shown, "имя файла: report.pdf")
	assert.Contains(t, shown, "размер: 204800 байт")
	assert.Contains(t, d.ok(filePassword+"\n", "list", "-type", "file"), "отчёт")

	empty, _ := writeContent(t, dir, "empty.txt", 0)
	emptyID := strings.TrimSpace(d.ok(filePassword+"\n", "add", "file", "-name", "пустой", "-path", empty))
	requireDownload(t, d, emptyID, nil)

	assert.Contains(t, d.ok(filePassword+"\n", "edit", id[:8], "-name", "отчёт-2026"), "версия 2")
	requireDownload(t, d, id, content)

	replacement, newContent := writeContent(t, dir, "report-v2.pdf", 70<<10)
	assert.Contains(t, d.ok(filePassword+"\n", "edit", id, "-path", replacement), "версия 3")
	requireDownload(t, d, id, newContent)
	assert.Contains(t, d.ok(filePassword+"\n", "show", id), "имя файла: report-v2.pdf")

	assert.Contains(t, d.ok(filePassword+"\n", "delete", id), "удалена")
	code, _, stderr := d.run(filePassword+"\n", "download", id, "-out", filepath.Join(t.TempDir(), "gone.bin"))
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "запись не найдена")
}

func TestFileSizeLimit(t *testing.T) {
	srv := launchWith(t, pgtest.DSN(t), map[string]string{"MAX_FILE_SIZE": "1024"})
	d := newDevice(t, srv)
	dir := t.TempDir()

	exact, exactContent := writeContent(t, dir, "exact.bin", 1008)
	id := strings.TrimSpace(d.ok(filePassword+"\n", "add", "file", "-name", "ровно в предел", "-path", exact))
	requireDownload(t, d, id, exactContent)

	over, _ := writeContent(t, dir, "over.bin", 1009)
	code, _, stderr := d.run(filePassword+"\n", "add", "file", "-name", "больше предела", "-path", over)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "размер больше допустимого")
	assert.NotContains(t, stderr, "show")
	assert.NotContains(t, d.ok(filePassword+"\n", "list"), "больше предела")

	code, _, stderr = d.run(filePassword+"\n", "edit", id, "-path", over)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "размер больше допустимого")
	requireDownload(t, d, id, exactContent)
}

func countFile(t *testing.T, id string) (items, chunks int) {
	t.Helper()

	pool := pgtest.Pool(t)
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM items WHERE id = $1`, id).Scan(&items))
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM file_chunks WHERE item_id = $1`, id).Scan(&chunks))
	return items, chunks
}

func uploadHeader(id string, size int64) *pb.UploadFileRequest {
	return pb.UploadFileRequest_builder{
		Header: pb.FileHeader_builder{Id: id, Data: []byte("meta"), Size: size}.Build(),
	}.Build()
}

func uploadChunk() *pb.UploadFileRequest {
	return pb.UploadFileRequest_builder{Chunk: make([]byte, domain.MaxChunk)}.Build()
}

func TestUploadStoppedByShutdown(t *testing.T) {
	srv := launchWith(t, pgtest.DSN(t), map[string]string{"SHUTDOWN_TIMEOUT": "1s"})
	c := srv.connect(t)
	token, err := c.register(t, randomLogin(t), authKey(1))
	require.NoError(t, err)
	ctx := withToken(t.Context(), token.GetToken())

	canceledID := string(domain.NewUserID())
	canceledCtx, cancel := context.WithCancel(ctx)
	canceled, err := c.vault.UploadFile(canceledCtx)
	require.NoError(t, err)
	require.NoError(t, canceled.Send(uploadHeader(canceledID, 3*domain.MaxChunk)))
	require.NoError(t, canceled.Send(uploadChunk()))
	require.NoError(t, canceled.Send(uploadChunk()))
	cancel()

	stuckID := string(domain.NewUserID())
	stuck, err := c.vault.UploadFile(ctx)
	require.NoError(t, err)
	require.NoError(t, stuck.Send(uploadHeader(stuckID, 2*domain.MaxChunk)))
	require.NoError(t, stuck.Send(uploadChunk()))
	pool := pgtest.Pool(t)
	require.Eventually(t, func() bool {
		var copying int
		err := pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND state <> 'idle' AND query ILIKE 'copy%file_chunks%'`).Scan(&copying)
		return err == nil && copying == 1
	}, 5*time.Second, 10*time.Millisecond, "зависшая загрузка не дошла до COPY")

	start := time.Now()
	require.NoError(t, srv.stop())
	elapsed := time.Since(start)

	assert.GreaterOrEqual(t, elapsed, time.Second)
	assert.Less(t, elapsed, 3*time.Second)
	assert.Equal(t, codes.Unavailable, status.Code(stuck.RecvMsg(new(pb.ItemVersion))))
	for _, id := range []string{canceledID, stuckID} {
		items, chunks := countFile(t, id)
		assert.Zero(t, items, id)
		assert.Zero(t, chunks, id)
	}
}

func TestOTPEndToEnd(t *testing.T) {
	srv := launch(t, pgtest.DSN(t))
	d := newDevice(t, srv)

	id := strings.TrimSpace(d.ok(filePassword+"\njbsw y3dp ehpk 3pxp\n", "add", "otp", "-name", "почта", "-issuer", "Почта"))
	code := strings.TrimSpace(d.ok(filePassword+"\n", "otp", id[:8]))
	assert.Regexp(t, `^[0-9]{6}$`, code)
	assert.Contains(t, d.ok(filePassword+"\n", "show", id), "секрет: ********")
	assert.Contains(t, d.ok(filePassword+"\n", "list", "-type", "otp"), "почта")
}
