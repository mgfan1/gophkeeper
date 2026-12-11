package grpcapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

const (
	callMethod   = "/test.Probe/Call"
	streamMethod = "/test.Probe/Stream"
)

type probeServer struct {
	call   func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
	stream func(req *wrapperspb.StringValue, ss grpc.ServerStream) error
}

var probeDesc = grpc.ServiceDesc{
	ServiceName: "test.Probe",
	HandlerType: (*any)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Call",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			req := new(wrapperspb.StringValue)
			if err := dec(req); err != nil {
				return nil, err
			}
			probe := srv.(*probeServer)
			handler := func(ctx context.Context, req any) (any, error) {
				return probe.call(ctx, req.(*wrapperspb.StringValue))
			}
			return interceptor(ctx, req, &grpc.UnaryServerInfo{Server: srv, FullMethod: callMethod}, handler)
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Stream",
		ServerStreams: true,
		Handler: func(srv any, ss grpc.ServerStream) error {
			req := new(wrapperspb.StringValue)
			if err := ss.RecvMsg(req); err != nil {
				return err
			}
			return srv.(*probeServer).stream(req, ss)
		},
	}},
}

type logLines chan map[string]any

func (l logLines) Write(p []byte) (int, error) {
	var line map[string]any
	if err := json.Unmarshal(p, &line); err != nil {
		return 0, err
	}
	l <- line
	return len(p), nil
}

func (l logLines) next(t *testing.T, msg string) map[string]any {
	t.Helper()

	for {
		select {
		case line := <-l:
			if line["msg"] == msg {
				return line
			}
		case <-t.Context().Done():
			require.FailNow(t, "нет строки лога "+msg)
			return nil
		}
	}
}

func startProbe(t *testing.T, probe *probeServer, inner ...grpc.UnaryServerInterceptor) (*grpc.ClientConn, logLines) {
	t.Helper()

	bundle, err := certgen.Issue([]string{"localhost"})
	require.NoError(t, err)
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)

	logs := make(logLines, 100)
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})),
		grpc.ChainUnaryInterceptor(append([]grpc.UnaryServerInterceptor{UnaryLogging(logger), UnaryRecovery(logger)}, inner...)...),
		grpc.ChainStreamInterceptor(StreamLogging(logger), StreamRecovery(logger)),
	)
	srv.RegisterService(&probeDesc, probe)
	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			RootCAs:    bundle.CertPool(),
			ServerName: "localhost",
			MinVersion: tls.VersionTLS12,
		})),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn, logs
}

func invoke(ctx context.Context, conn *grpc.ClientConn, text string) (*wrapperspb.StringValue, error) {
	resp := new(wrapperspb.StringValue)
	err := conn.Invoke(ctx, callMethod, wrapperspb.String(text), resp)
	return resp, err
}

func echo(_ context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	return req, nil
}

func TestSuccessfulCall(t *testing.T) {
	t.Parallel()

	conn, logs := startProbe(t, &probeServer{call: echo})
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer token-marker")

	resp, err := invoke(ctx, conn, "payload-marker")
	require.NoError(t, err)
	assert.Equal(t, "payload-marker", resp.GetValue())

	line := logs.next(t, "вызов")
	assert.Equal(t, callMethod, line["method"])
	assert.Equal(t, "OK", line["code"])
	assert.Equal(t, "INFO", line["level"])
	assert.IsType(t, float64(0), line["duration_ms"])
	assert.NotContains(t, line, "user_id")
	raw, err := json.Marshal(line)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "token-marker")
	assert.NotContains(t, string(raw), "payload-marker")
}

func TestUserIDFromInnerInterceptor(t *testing.T) {
	t.Parallel()

	auth := func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		setUserID(ctx, "0b6f6f44-6d61-4f43-9a6e-6a3b5d2c1e0f")
		return handler(ctx, req)
	}
	conn, logs := startProbe(t, &probeServer{call: echo}, auth)

	_, err := invoke(t.Context(), conn, "x")
	require.NoError(t, err)
	assert.Equal(t, "0b6f6f44-6d61-4f43-9a6e-6a3b5d2c1e0f", logs.next(t, "вызов")["user_id"])
}

func TestPanicInHandler(t *testing.T) {
	t.Parallel()

	panicked := false
	conn, logs := startProbe(t, &probeServer{call: func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		if !panicked {
			panicked = true
			panic("boom")
		}
		return echo(ctx, req)
	}})

	_, err := invoke(t.Context(), conn, "x")
	st, _ := status.FromError(err)
	assert.Equal(t, codes.Internal, st.Code())
	assert.Equal(t, "внутренняя ошибка сервера", st.Message())

	panicLine := logs.next(t, "паника в обработчике")
	assert.Equal(t, "ERROR", panicLine["level"])
	assert.Equal(t, callMethod, panicLine["method"])
	assert.Equal(t, "boom", panicLine["panic"])
	assert.Contains(t, panicLine["stack"], "goroutine")
	callLine := logs.next(t, "вызов")
	assert.Equal(t, "Internal", callLine["code"])

	_, err = invoke(t.Context(), conn, "x")
	require.NoError(t, err)
}

func TestPanicInStream(t *testing.T) {
	t.Parallel()

	conn, logs := startProbe(t, &probeServer{stream: func(req *wrapperspb.StringValue, ss grpc.ServerStream) error {
		if err := ss.SendMsg(req); err != nil {
			return err
		}
		panic("boom")
	}})

	stream, err := conn.NewStream(t.Context(), &probeDesc.Streams[0], streamMethod)
	require.NoError(t, err)
	require.NoError(t, stream.SendMsg(wrapperspb.String("first")))
	require.NoError(t, stream.CloseSend())

	got := new(wrapperspb.StringValue)
	require.NoError(t, stream.RecvMsg(got))
	assert.Equal(t, "first", got.GetValue())
	err = stream.RecvMsg(got)
	assert.Equal(t, codes.Internal, status.Code(err))

	assert.Equal(t, streamMethod, logs.next(t, "паника в обработчике")["method"])
	assert.Equal(t, "Internal", logs.next(t, "вызов")["code"])
}

func TestInternalError(t *testing.T) {
	t.Parallel()

	conn, logs := startProbe(t, &probeServer{call: func(ctx context.Context, _ *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		return nil, toStatus(ctx, errors.New("dial tcp 10.0.0.5:5432: connection refused"))
	}})

	_, err := invoke(t.Context(), conn, "x")
	st, _ := status.FromError(err)
	assert.Equal(t, codes.Internal, st.Code())
	assert.NotContains(t, st.Message(), "10.0.0.5")

	line := logs.next(t, "вызов")
	assert.Equal(t, "ERROR", line["level"])
	assert.Equal(t, "dial tcp 10.0.0.5:5432: connection refused", line["error"])
}

func TestClientCancel(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	conn, logs := startProbe(t, &probeServer{call: func(ctx context.Context, _ *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		close(started)
		<-ctx.Done()
		return nil, toStatus(ctx, ctx.Err())
	}})

	ctx, cancel := context.WithCancel(t.Context())
	errs := make(chan error, 1)
	go func() {
		_, err := invoke(ctx, conn, "x")
		errs <- err
	}()
	<-started
	cancel()

	assert.Equal(t, codes.Canceled, status.Code(<-errs))
	assert.Equal(t, "Canceled", logs.next(t, "вызов")["code"])
}
