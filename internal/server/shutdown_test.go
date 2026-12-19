package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

type bubble struct {
	conn       *grpc.ClientConn
	logs       logLines
	stop       context.CancelFunc
	done       chan struct{}
	err        error
	poolClosed chan struct{}
}

func (b *bubble) wait() error {
	<-b.done
	return b.err
}

func startBubble(t *testing.T, p *probe, timeout time.Duration, wrap func(net.Listener) net.Listener,
	dial func(net.Conn) net.Conn,
) *bubble {
	t.Helper()

	return startBubbleWith(t, func(srv *grpc.Server) { srv.RegisterService(&probeDesc, p) }, timeout, wrap, dial)
}

func startBubbleWith(t *testing.T, register func(srv *grpc.Server), timeout time.Duration,
	wrap func(net.Listener) net.Listener, dial func(net.Conn) net.Conn,
) *bubble {
	t.Helper()

	bundle, cert := issue(t)
	b := &bubble{
		logs:       make(logLines, 1000),
		done:       make(chan struct{}),
		poolClosed: make(chan struct{}),
	}
	logger := slog.New(slog.NewJSONHandler(b.logs, nil))
	srv, healthSrv := newGRPCServer(cert, logger, nil)
	register(srv)

	buf := bufconn.Listen(1 << 20)
	var lis net.Listener = buf
	if wrap != nil {
		lis = wrap(buf)
	}
	ctx, stop := context.WithCancel(context.Background())
	b.stop = stop
	var closeOnce sync.Once
	go func() {
		b.err = serve(ctx, srv, healthSrv, lis, timeout, func() { closeOnce.Do(func() { close(b.poolClosed) }) }, logger)
		close(b.done)
	}()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			c, err := buf.DialContext(ctx)
			if err != nil || dial == nil {
				return c, err
			}
			return dial(c), nil
		}),
		grpc.WithTransportCredentials(clientCreds(bundle)),
	)
	require.NoError(t, err)
	b.conn = conn
	t.Cleanup(func() {
		_ = conn.Close()
		stop()
		<-b.done
	})
	return b
}

func finished(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestShutdownWaitsForCall(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		b := startBubble(t, &probe{wait: func(context.Context) error {
			close(entered)
			<-release
			return nil
		}}, 10*time.Second, nil, nil)

		callErr := make(chan error, 1)
		go func() { callErr <- callWait(context.Background(), b.conn) }()
		<-entered
		start := time.Now()
		b.stop()

		time.Sleep(2 * time.Second)
		synctest.Wait()
		assert.False(t, finished(b.poolClosed))
		close(release)

		require.NoError(t, <-callErr)
		require.NoError(t, b.wait())
		assert.Equal(t, 2*time.Second, time.Since(start))
		assert.True(t, finished(b.poolClosed))
		for _, line := range b.logs.drain() {
			assert.NotEqual(t, "WARN", line["level"], line["msg"])
		}
	})
}

func TestNewCallDuringShutdown(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		entered, release := make(chan struct{}), make(chan struct{})
		b := startBubble(t, &probe{wait: func(context.Context) error {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			return nil
		}}, 10*time.Second, nil, nil)

		callErr := make(chan error, 1)
		go func() { callErr <- callWait(context.Background(), b.conn) }()
		<-entered
		b.stop()
		synctest.Wait()

		err := callWait(context.Background(), b.conn)
		assert.Equal(t, codes.Unavailable, status.Code(err))
		assert.Equal(t, int32(1), calls.Load())

		close(release)
		require.NoError(t, <-callErr)
		require.NoError(t, b.wait())
	})
}

func TestShutdownTimeoutCancelsStream(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		b := startBubble(t, &probe{hold: func(ctx context.Context, _ grpc.ServerStream) error {
			close(entered)
			<-ctx.Done()
			return status.FromContextError(ctx.Err()).Err()
		}}, time.Second, nil, nil)

		stream, err := openHold(context.Background(), b.conn)
		require.NoError(t, err)
		<-entered
		start := time.Now()
		b.stop()

		err = stream.RecvMsg(new(emptypb.Empty))
		assert.Equal(t, codes.Unavailable, status.Code(err))
		require.NoError(t, b.wait())
		assert.Equal(t, time.Second, time.Since(start))
		expired := b.logs.next(t, "срок остановки истёк, вызовы прерваны")
		assert.Equal(t, "1s", expired["timeout"])
		assert.Equal(t, "WARN", expired["level"])
		assert.True(t, finished(b.poolClosed))
	})
}

func TestShutdownWaitsForStuckHandler(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var exited atomic.Bool
		b := startBubble(t, &probe{wait: func(context.Context) error {
			close(entered)
			<-release
			exited.Store(true)
			return nil
		}}, time.Second, nil, nil)

		go func() { _ = callWait(context.Background(), b.conn) }()
		<-entered
		b.stop()

		time.Sleep(5 * time.Second)
		synctest.Wait()
		assert.False(t, finished(b.poolClosed), "пул закрыт под работающим обработчиком")
		select {
		case <-b.done:
			assert.Fail(t, "serve вернулся раньше обработчика")
		default:
		}

		close(release)
		require.NoError(t, b.wait())
		assert.True(t, exited.Load())
		assert.True(t, finished(b.poolClosed))
	})
}

func TestHealthNotServingOnShutdown(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := startBubble(t, &probe{}, time.Second, nil, nil)
		watch, err := healthpb.NewHealthClient(b.conn).Watch(context.Background(), &healthpb.HealthCheckRequest{})
		require.NoError(t, err)
		first, err := watch.Recv()
		require.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_SERVING, first.GetStatus())

		b.stop()

		second, err := watch.Recv()
		require.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_NOT_SERVING, second.GetStatus())
		_, err = watch.Recv()
		require.Error(t, err)
		require.NoError(t, b.wait())
	})
}

func TestSixtyFifthStreamWaits(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var entered atomic.Int32
		release := make(chan struct{})
		b := startBubble(t, &probe{hold: func(context.Context, grpc.ServerStream) error {
			entered.Add(1)
			<-release
			return nil
		}}, time.Second, nil, nil)

		for range maxConcurrentStreams {
			_, err := openHold(context.Background(), b.conn)
			require.NoError(t, err)
		}
		synctest.Wait()
		require.Equal(t, int32(maxConcurrentStreams), entered.Load())

		go func() { _, _ = openHold(context.Background(), b.conn) }()
		synctest.Wait()
		assert.Equal(t, int32(maxConcurrentStreams), entered.Load())

		release <- struct{}{}
		synctest.Wait()
		assert.Equal(t, int32(maxConcurrentStreams+1), entered.Load())

		close(release)
	})
}

type closeNotifyListener struct {
	net.Listener
	closed chan time.Time
}

func (l *closeNotifyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &closeNotifyConn{Conn: c, closed: l.closed}, nil
}

type closeNotifyConn struct {
	net.Conn
	once   sync.Once
	closed chan time.Time
}

func (c *closeNotifyConn) Close() error {
	c.once.Do(func() { c.closed <- time.Now() })
	return c.Conn.Close()
}

type silentConn struct {
	net.Conn
	silent  *atomic.Bool
	release chan struct{}
}

func (c *silentConn) Write(p []byte) (int, error) {
	if c.silent.Load() {
		<-c.release
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

func TestKeepaliveClosesSilentClient(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		closed := make(chan time.Time, 1)
		var silent atomic.Bool
		release := make(chan struct{})
		b := startBubble(t, &probe{wait: func(context.Context) error { return nil }}, time.Second,
			func(l net.Listener) net.Listener { return &closeNotifyListener{Listener: l, closed: closed} },
			func(c net.Conn) net.Conn { return &silentConn{Conn: c, silent: &silent, release: release} },
		)

		require.NoError(t, callWait(context.Background(), b.conn))
		synctest.Wait()
		start := time.Now()
		silent.Store(true)

		closedAt := <-closed
		assert.Equal(t, keepaliveTime+keepaliveTimeout, closedAt.Sub(start))
		close(release)
	})
}

func TestServeStoppedBeforeStart(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		_, cert := issue(t)
		logger := slog.New(slog.NewJSONHandler(make(logLines, 100), nil))
		srv, healthSrv := newGRPCServer(cert, logger, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		poolClosed := false

		err := serve(ctx, srv, healthSrv, bufconn.Listen(1<<20), time.Second, func() { poolClosed = true }, logger)

		require.NoError(t, err)
		assert.True(t, poolClosed)
	})
}

type brokenListener struct {
	net.Listener
	accepted atomic.Int32
	broken   chan struct{}
}

func (l *brokenListener) Accept() (net.Conn, error) {
	if l.accepted.Add(1) == 1 {
		return l.Listener.Accept()
	}
	<-l.broken
	return nil, errors.New("listener broken")
}

func TestServeErrorWaitsForHandlers(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var exited atomic.Bool
		broken := make(chan struct{})
		b := startBubble(t, &probe{wait: func(context.Context) error {
			close(entered)
			<-release
			exited.Store(true)
			return nil
		}}, 10*time.Second, func(l net.Listener) net.Listener { return &brokenListener{Listener: l, broken: broken} }, nil)

		go func() { _ = callWait(context.Background(), b.conn) }()
		<-entered
		close(broken)

		time.Sleep(time.Second)
		synctest.Wait()
		assert.False(t, finished(b.poolClosed), "пул закрыт под работающим обработчиком")

		close(release)
		require.EqualError(t, b.wait(), "listener broken")
		assert.True(t, exited.Load())
		assert.True(t, finished(b.poolClosed))
	})
}
