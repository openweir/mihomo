//go:build darwin || linux

package socks

import (
	"net"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter/inbound"
	N "github.com/metacubex/mihomo/common/net"
	"github.com/metacubex/mihomo/component/auth"
	"github.com/metacubex/mihomo/component/keepalive"
	authStore "github.com/metacubex/mihomo/listener/auth"
	"github.com/metacubex/mihomo/transport/socks5"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// keepAlive returns the idle time and interval in seconds and the count, or nothing when the probes are off.
func keepAlive(t *testing.T, conn *net.TCPConn) (values []int) {
	t.Helper()
	options := []int{unix.TCP_KEEPINTVL, unix.TCP_KEEPCNT}
	if runtime.GOOS == "darwin" {
		options = append([]int{0x10}, options...) // TCP_KEEPALIVE
	} else {
		options = append([]int{0x4}, options...) // TCP_KEEPIDLE
	}
	raw, err := conn.SyscallConn()
	require.NoError(t, err)
	require.NoError(t, raw.Control(func(fd uintptr) {
		on, err := syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
		require.NoError(t, err)
		if on == 0 {
			return
		}
		for _, option := range options {
			value, err := syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, option)
			require.NoError(t, err)
			values = append(values, value)
		}
	}))
	return values
}

func TestAssociationKeepsItsConnectionAlive(t *testing.T) {
	old := keepalive.DisableKeepAlive()
	t.Cleanup(func() { keepalive.SetDisableKeepAlive(old) })
	keepalive.SetDisableKeepAlive(true) // as on Android

	login := testAuthenticator("user", "pass")
	for _, test := range []struct {
		name          string
		authenticator auth.Authenticator
		command       socks5.Command
		want          []int
	}{
		{"association", login, socks5.CmdUDPAssociate, []int{30, 15, 4}},
		{"association without a login", nil, socks5.CmdUDPAssociate, nil},
		{"connection", login, socks5.CmdConnect, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			l, err := inbound.NewListenConfig().Listen(t.Context(), "tcp", "127.0.0.1:0")
			require.NoError(t, err)
			defer l.Close()
			client, err := net.Dial("tcp", l.Addr().String())
			require.NoError(t, err)
			defer client.Close()
			require.NoError(t, client.SetDeadline(time.Now().Add(testTimeout)))
			server, err := l.Accept()
			require.NoError(t, err)
			require.Empty(t, keepAlive(t, server.(*net.TCPConn)))

			tunnel := &testTunnel{conns: make(chan net.Conn, 1)}
			go HandleSocks5(N.NewBufferedConn(server), tunnel, authStore.NewAuthStore(test.authenticator))
			_, err = socks5.ClientHandshake(client, testTarget, test.command, testUser)
			require.NoError(t, err)
			require.Equal(t, test.want, keepAlive(t, server.(*net.TCPConn)))
		})
	}
}
