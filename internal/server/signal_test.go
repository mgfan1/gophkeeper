package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/mgfan1/gophkeeper/internal/pgtest"
)

const signalHelperEnv = "GOPHKEEPER_SIGNAL_HELPER"

func TestSecondSignalKillsStuckShutdown(t *testing.T) {
	if os.Getenv(signalHelperEnv) != "" {
		runSignalHelper(t)
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("на Windows сигнал SIGINT подпроцессу не доставить")
	}
	t.Parallel()

	bundle, _ := issue(t)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	require.NoError(t, os.WriteFile(certFile, bundle.ServerCert, 0o600))
	require.NoError(t, os.WriteFile(keyFile, bundle.ServerKey, 0o600))

	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSecondSignalKillsStuckShutdown$")
	helper.Env = append(os.Environ(),
		signalHelperEnv+"="+certFile+string(os.PathListSeparator)+keyFile,
		pgtest.EnvDSN+"=",
	)
	stdout, err := helper.StdoutPipe()
	require.NoError(t, err)
	stderr, err := helper.StderrPipe()
	require.NoError(t, err)
	require.NoError(t, helper.Start())

	out := bufio.NewScanner(stdout)
	require.True(t, out.Scan())
	conn, err := grpc.NewClient(out.Text(), grpc.WithTransportCredentials(clientCreds(bundle)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	go func() { _ = callWait(context.Background(), conn) }()
	require.True(t, out.Scan())
	assert.Equal(t, "entered", out.Text())

	require.NoError(t, helper.Process.Signal(syscall.SIGTERM))
	logs := bufio.NewScanner(stderr)
	for logs.Scan() {
		if strings.Contains(logs.Text(), `"msg":"остановка"`) {
			break
		}
	}
	go func() { _, _ = io.Copy(io.Discard, stderr) }()

	exited := make(chan error, 1)
	go func() { exited <- helper.Wait() }()
	for {
		require.NoError(t, helper.Process.Signal(os.Interrupt))
		select {
		case err := <-exited:
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr)
			assert.Equal(t, "signal: interrupt", exitErr.Error())
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func runSignalHelper(t *testing.T) {
	t.Helper()

	files := filepath.SplitList(os.Getenv(signalHelperEnv))
	require.Len(t, files, 2)
	cert, err := tls.LoadX509KeyPair(files[0], files[1])
	require.NoError(t, err)

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	srv, healthSrv := newGRPCServer(cert, logger, nil)
	srv.RegisterService(&probeDesc, &probe{wait: func(context.Context) error {
		fmt.Println("entered")
		<-make(chan struct{})
		return nil
	}})
	lis, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	fmt.Println(lis.Addr().String())

	ctx, stop := notifyContext(context.Background())
	defer stop()
	_ = serve(ctx, srv, healthSrv, lis, time.Hour, func() {}, logger)
}
