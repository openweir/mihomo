package inbound

import (
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/metacubex/sing/common"
	"github.com/stretchr/testify/require"
)

var testRemoteAddr = &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 1000}

// testListener hands out the connections made to it even after Close, as an Accept that Close overtakes does.
type testListener struct {
	net.Listener
	conns chan net.Conn
}

func (l *testListener) Accept() (net.Conn, error) { return <-l.conns, nil }

func (l *testListener) Close() error { return nil }

func (l *testListener) dial(addr net.Addr) net.Conn {
	client, server := net.Pipe()
	l.conns <- testConn{Conn: server, addr: addr}
	return client
}

type testConn struct {
	net.Conn
	addr net.Addr
}

func (c testConn) RemoteAddr() net.Addr { return c.addr }

func newTestListener() (*testListener, *remoteConnListener) {
	l := &testListener{conns: make(chan net.Conn, 1)}
	return l, CloseRemoteConns(l).(*remoteConnListener)
}

func requireState(t *testing.T, client net.Conn, want error) {
	t.Helper()
	_ = client.SetReadDeadline(time.Now()) // fails on one that the listener closed
	_, err := client.Read(make([]byte, 1))
	require.ErrorIs(t, err, want)
}

var (
	stillOpen = os.ErrDeadlineExceeded
	hungUp    = io.EOF
)

func TestRemoteConnsCloseWithTheirListener(t *testing.T) {
	for _, test := range []struct {
		addr net.Addr
		want error
	}{
		{testRemoteAddr, hungUp},
		{&net.TCPAddr{IP: net.ParseIP("fe80::1"), Zone: "en0"}, hungUp},
		{&net.UnixAddr{Name: "socket", Net: "unix"}, hungUp},
		{&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}, stillOpen},
		{&net.TCPAddr{IP: net.ParseIP("::ffff:127.0.0.1")}, stillOpen},
		{&net.TCPAddr{IP: net.IPv6loopback}, stillOpen},
	} {
		t.Run(test.addr.String(), func(t *testing.T) {
			dialer, l := newTestListener()
			client := dialer.dial(test.addr)
			_, err := l.Accept()
			require.NoError(t, err)
			requireState(t, client, stillOpen)
			require.NoError(t, l.Close())
			requireState(t, client, test.want)
		})
	}
}

func TestRemoteConnAcceptedWhileItsListenerCloses(t *testing.T) {
	dialer, l := newTestListener()
	client := dialer.dial(testRemoteAddr)
	require.NoError(t, l.Close())
	_, err := l.Accept()
	require.ErrorIs(t, err, net.ErrClosed)
	requireState(t, client, hungUp)

	for i := 0; i < 1000; i++ {
		dialer, l := newTestListener()
		client := dialer.dial(testRemoteAddr)
		accepted := make(chan struct{})
		go func() {
			defer close(accepted)
			_, _ = l.Accept()
		}()
		require.NoError(t, l.Close())
		<-accepted
		requireState(t, client, hungUp)
	}
}

func TestRemoteConnIsForgottenWhenItEnds(t *testing.T) {
	dialer, l := newTestListener()
	first := dialer.dial(testRemoteAddr)
	conn, err := l.Accept()
	require.NoError(t, err)
	second := dialer.dial(testRemoteAddr)
	_, err = l.Accept()
	require.NoError(t, err)

	require.NoError(t, conn.Close())
	require.Len(t, l.conns, 1)
	requireState(t, first, hungUp)
	requireState(t, second, stillOpen)
	require.NoError(t, l.Close())
	require.NoError(t, conn.Close())
	requireState(t, second, hungUp)
}

// Half-closing a tunnel and the keep-alive of a UDP association need the socket.
func TestRemoteConnGivesItsSocket(t *testing.T) {
	socket := &net.TCPConn{}
	found, ok := common.Cast[*net.TCPConn](net.Conn(&remoteConn{Conn: socket}))
	require.True(t, ok)
	require.Same(t, socket, found)
}
