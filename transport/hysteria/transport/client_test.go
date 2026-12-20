package transport

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/metacubex/mihomo/transport/hysteria/obfs"
)

type hopTestDialer struct {
	addr    net.Addr
	listens int
}

func (d *hopTestDialer) Context() context.Context {
	return context.Background()
}

func (d *hopTestDialer) RemoteAddr(string) (net.Addr, error) {
	return d.addr, nil
}

func (d *hopTestDialer) ListenPacket(net.Addr) (net.PacketConn, error) {
	d.listens++
	return hopTestConn{}, nil
}

type hopTestConn struct{ net.PacketConn }

func (hopTestConn) ReadFrom([]byte) (int, net.Addr, error) { return 0, nil, net.ErrClosed }
func (hopTestConn) Close() error                           { return nil }

func TestHoppingOpensOneInitialSocket(t *testing.T) {
	for _, o := range []obfs.Obfuscator{nil, obfs.NewXPlusObfuscator([]byte("password"))} {
		d := &hopTestDialer{addr: &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 443}}
		pc, err := new(ClientTransport).quicPacketConn("udp", d.addr, "443-444", o, time.Hour, d)
		if err != nil {
			t.Fatal(err)
		}
		_ = pc.Close()
		if d.listens != 1 {
			t.Fatalf("obfs %T: got %d initial listens, want 1", o, d.listens)
		}
	}
}
