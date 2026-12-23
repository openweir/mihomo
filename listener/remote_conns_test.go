package listener

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter/inbound"
	C "github.com/metacubex/mihomo/constant"
	authStore "github.com/metacubex/mihomo/listener/auth"
	LC "github.com/metacubex/mihomo/listener/config"
	LH "github.com/metacubex/mihomo/listener/http"
	"github.com/metacubex/mihomo/listener/mixed"
	"github.com/metacubex/mihomo/listener/socks"
	"github.com/metacubex/mihomo/transport/socks5"

	"github.com/metacubex/http"
	"github.com/stretchr/testify/require"
)

const testTarget = "192.0.2.2:80"

// testTunnel answers HTTP requests and echoes everything else.
type testTunnel struct{ C.Tunnel }

func (testTunnel) HandleTCPConn(conn net.Conn, metadata *C.Metadata) {
	defer conn.Close()
	if metadata.Type != C.HTTP {
		_, _ = io.Copy(conn, conn)
		return
	}
	reader := bufio.NewReader(conn)
	for {
		if _, err := http.ReadRequest(reader); err != nil {
			return
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 204 No Content\r\n\r\n")
	}
}

// testListenConfig makes each client look like one at addr.
type testListenConfig struct {
	C.InboundListenConfig
	addr net.Addr
}

func (l testListenConfig) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	listener, err := l.InboundListenConfig.Listen(ctx, network, address)
	return testListener{Listener: listener, addr: l.addr}, err
}

type testListener struct {
	net.Listener
	addr net.Addr
}

func (l testListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	return testConn{Conn: conn, addr: l.addr}, err
}

type testConn struct {
	net.Conn
	addr net.Addr
}

func (c testConn) RemoteAddr() net.Addr { return c.addr }

func httpRequest(conn net.Conn, method, url string) error {
	if _, err := fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: keep-alive\r\n\r\n", method, url, testTarget); err != nil {
		return err
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: method})
	if err == nil && response.StatusCode/100 != 2 {
		err = fmt.Errorf("status %d", response.StatusCode)
	}
	return err
}

func echo(conn net.Conn) error {
	if _, err := conn.Write([]byte("x")); err != nil {
		return err
	}
	_, err := io.ReadFull(conn, make([]byte, 1))
	return err
}

type start func(LC.AuthServer, C.InboundListenConfig, C.Tunnel, ...inbound.Addition) (C.Listener, error)

func startOf[L C.Listener](new func(LC.AuthServer, C.InboundListenConfig, C.Tunnel, ...inbound.Addition) (L, error)) start {
	return func(config LC.AuthServer, lc C.InboundListenConfig, tunnel C.Tunnel, additions ...inbound.Addition) (C.Listener, error) {
		return new(config, lc, tunnel, additions...)
	}
}

func TestListenersCloseTheirRemoteConns(t *testing.T) {
	type protocol struct {
		open, use func(net.Conn) error
	}
	mixedStart, httpStart, socksStart := startOf(mixed.NewWithConfig), startOf(LH.NewWithConfig), startOf(socks.NewWithConfig)
	get := func(conn net.Conn) error { return httpRequest(conn, http.MethodGet, "http://"+testTarget+"/") }
	keepAlive := protocol{open: get, use: get}
	httpTunnel := protocol{open: func(conn net.Conn) error { return httpRequest(conn, http.MethodConnect, testTarget) }, use: echo}
	socksTunnel := protocol{open: func(conn net.Conn) error {
		_, err := socks5.ClientHandshake(conn, socks5.ParseAddr(testTarget), socks5.CmdConnect, nil)
		return err
	}, use: echo}

	for _, test := range []struct {
		name  string
		start start
		protocol
	}{
		{"mixed keep-alive", mixedStart, keepAlive},
		{"mixed CONNECT", mixedStart, httpTunnel},
		{"mixed SOCKS5", mixedStart, socksTunnel},
		{"http keep-alive", httpStart, keepAlive},
		{"http CONNECT", httpStart, httpTunnel},
		{"socks SOCKS5", socksStart, socksTunnel},
	} {
		for _, client := range []struct {
			ip   string
			stay bool
		}{{"192.0.2.1", false}, {"127.0.0.1", true}} {
			t.Run(test.name+" from "+client.ip, func(t *testing.T) {
				config := LC.AuthServer{Enable: true, Listen: "127.0.0.1:0", AuthStore: authStore.NewAuthStore(nil)}
				lc := testListenConfig{InboundListenConfig: inbound.NewListenConfig(), addr: &net.TCPAddr{IP: net.ParseIP(client.ip), Port: 1000}}
				l, err := test.start(config, lc, testTunnel{}, inbound.WithInName("test"))
				require.NoError(t, err)
				conn, err := net.Dial("tcp", l.Address())
				require.NoError(t, err)
				defer conn.Close()
				require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
				require.NoError(t, test.open(conn))
				require.NoError(t, test.use(conn))

				require.NoError(t, l.Close())
				if client.stay {
					require.NoError(t, test.use(conn))
				} else {
					require.Error(t, test.use(conn))
				}
			})
		}
	}
}

func TestMixedPortIsNotReportedOpenWithoutItsUDPHalf(t *testing.T) {
	taken, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close()
	port := taken.LocalAddr().(*net.UDPAddr).Port
	defer ReCreateMixed(0, testTunnel{})
	ReCreateMixed(port, testTunnel{})
	require.Zero(t, GetPorts().MixedPort)
	require.NoError(t, taken.Close())
	ReCreateMixed(port, testTunnel{})
	require.Equal(t, port, GetPorts().MixedPort)
}
