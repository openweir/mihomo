package inbound

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/metacubex/mihomo/component/dialer"

	"github.com/stretchr/testify/require"
)

func setSocketHook(t *testing.T, hook dialer.SocketControl) {
	old := dialer.DefaultSocketHook
	t.Cleanup(func() { dialer.DefaultSocketHook = old })
	dialer.DefaultSocketHook = hook
}

func fileDescriptor(t *testing.T, conn syscall.RawConn) (fd uintptr) {
	t.Helper()
	require.NoError(t, conn.Control(func(f uintptr) { fd = f }))
	return fd
}

func TestListenPacketPassesItsSocketToTheHook(t *testing.T) {
	var hooked []uintptr
	setSocketHook(t, func(_, _ string, conn syscall.RawConn) error {
		hooked = append(hooked, fileDescriptor(t, conn))
		return nil
	})
	for address, want := range map[string]bool{
		"0.0.0.0:0": true, ":0": true, "127.0.0.1:0": false, "localhost:0": false, "[::1]:0": false,
	} {
		t.Run(address, func(t *testing.T) {
			hooked = nil
			pc, err := NewListenConfig().ListenPacket(context.Background(), "udp", address)
			require.NoError(t, err)
			defer pc.Close()
			if !want {
				require.Empty(t, hooked)
				return
			}
			raw, err := pc.(*net.UDPConn).SyscallConn()
			require.NoError(t, err)
			require.Equal(t, []uintptr{fileDescriptor(t, raw)}, hooked)
		})
	}

	hooked = nil
	l, err := NewListenConfig().Listen(context.Background(), "tcp", "0.0.0.0:0")
	require.NoError(t, err)
	defer l.Close()
	require.Empty(t, hooked)
}

func TestListenPacketFailsWithTheHook(t *testing.T) {
	refused := errors.New("refused")
	setSocketHook(t, func(string, string, syscall.RawConn) error { return refused })
	_, err := NewListenConfig().ListenPacket(context.Background(), "udp", "0.0.0.0:0")
	require.ErrorIs(t, err, refused)
	pc, err := NewListenConfig().ListenPacket(context.Background(), "udp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, pc.Close())
}

func TestListenPacketWithoutAHook(t *testing.T) {
	setSocketHook(t, nil)
	pc, err := NewListenConfig().ListenPacket(context.Background(), "udp", "0.0.0.0:0")
	require.NoError(t, err)
	require.NoError(t, pc.Close())
}
