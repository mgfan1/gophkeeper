package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

const (
	waitMethod = "/test.Probe/Wait"
	holdMethod = "/test.Probe/Hold"
)

type probe struct {
	wait func(ctx context.Context) error
	hold func(ctx context.Context, ss grpc.ServerStream) error
}

var probeDesc = grpc.ServiceDesc{
	ServiceName: "test.Probe",
	HandlerType: (*any)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Wait",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(emptypb.Empty)
			if err := dec(in); err != nil {
				return nil, err
			}
			handler := func(ctx context.Context, _ any) (any, error) {
				return &emptypb.Empty{}, srv.(*probe).wait(ctx)
			}
			return interceptor(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: waitMethod}, handler)
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Hold",
		ServerStreams: true,
		Handler: func(srv any, ss grpc.ServerStream) error {
			if err := ss.RecvMsg(new(emptypb.Empty)); err != nil {
				return err
			}
			return srv.(*probe).hold(ss.Context(), ss)
		},
	}},
}

func callWait(ctx context.Context, conn *grpc.ClientConn) error {
	return conn.Invoke(ctx, waitMethod, &emptypb.Empty{}, &emptypb.Empty{})
}

func openHold(ctx context.Context, conn *grpc.ClientConn) (grpc.ClientStream, error) {
	stream, err := conn.NewStream(ctx, &probeDesc.Streams[0], holdMethod)
	if err != nil {
		return nil, err
	}
	if err := stream.SendMsg(&emptypb.Empty{}); err != nil {
		return nil, err
	}
	return stream, stream.CloseSend()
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

func (l logLines) drain() []map[string]any {
	var lines []map[string]any
	for {
		select {
		case line := <-l:
			lines = append(lines, line)
		default:
			return lines
		}
	}
}

func issue(t *testing.T) (*certgen.Bundle, tls.Certificate) {
	t.Helper()

	bundle, err := certgen.Issue([]string{"localhost", "127.0.0.1", "::1"})
	require.NoError(t, err)
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	return bundle, cert
}

func clientCreds(bundle *certgen.Bundle) credentials.TransportCredentials {
	return credentials.NewTLS(&tls.Config{RootCAs: bundle.CertPool(), ServerName: "localhost", MinVersion: tls.VersionTLS12})
}
