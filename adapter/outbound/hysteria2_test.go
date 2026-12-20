package outbound

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"testing"

	"github.com/metacubex/mihomo/common/structure"
	"github.com/metacubex/mihomo/common/yaml"
	C "github.com/metacubex/mihomo/constant"
)

func TestHysteria2Bandwidth(t *testing.T) {
	decoder := structure.NewDecoder(structure.Option{TagName: "proxy", WeaklyTypedInput: true, KeyReplacer: structure.DefaultKeyReplacer})
	const mbps = 1_000_000 / 8
	for _, tc := range []struct {
		name     string
		config   string
		wantUp   uint64
		wantDown uint64
	}{
		{"omitted", "", 0, 100 * mbps},
		{"empty down", `down: ""`, 0, 100 * mbps},
		{"upload only", "up: 30 Mbps", 30 * mbps, 100 * mbps},
		{"integer zero", "down: 0", 0, 0},
		{"quoted zero", `down: "0"`, 0, 0},
		{"with units", `down: "50 Mbps"`, 0, 50 * mbps},
		{"without units", "up: 10\ndown: 50", 10 * mbps, 50 * mbps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mapping map[string]any
			if err := yaml.Unmarshal([]byte("name: hy2-test\nserver: 192.0.2.1\nport: 443\n"+tc.config), &mapping); err != nil {
				t.Fatal(err)
			}
			var option Hysteria2Option
			if err := decoder.Decode(mapping, &option); err != nil {
				t.Fatal(err)
			}
			up, down := option.bandwidth()
			if up != tc.wantUp || down != tc.wantDown {
				t.Fatalf("bandwidth = (%d, %d), want (%d, %d)", up, down, tc.wantUp, tc.wantDown)
			}
		})
	}
}

type hysteriaBufferConn struct {
	nopPacketConn
	read, write []int
}

func (c *hysteriaBufferConn) SetReadBuffer(size int) error {
	c.read = append(c.read, size)
	return net.ErrClosed
}

func (c *hysteriaBufferConn) SetWriteBuffer(size int) error {
	c.write = append(c.write, size)
	return net.ErrClosed
}

type hysteriaBufferDialer struct {
	C.Dialer
	pc  net.PacketConn
	err error
}

func (d *hysteriaBufferDialer) ListenPacket(context.Context, string, string, netip.AddrPort) (net.PacketConn, error) {
	return d.pc, d.err
}

func TestHysteriaObfsDialerPassthrough(t *testing.T) {
	for _, d := range []*hysteriaBufferDialer{
		{pc: &nopPacketConn{}},
		{err: net.ErrClosed},
	} {
		got, err := hysteriaObfsDialer{d}.ListenPacket(t.Context(), "udp", "", netip.AddrPort{})
		if got != d.pc || err != d.err {
			t.Fatalf("ListenPacket returned (%T, %v), want (%T, %v)", got, err, d.pc, d.err)
		}
	}
}

func TestHysteria2PacketBuffers(t *testing.T) {
	for _, tc := range []struct {
		name, obfs, ports string
		wrapped           bool
		want              []int
	}{
		{"plain", "", "", false, nil},
		{"plain hopping", "", "443-444", false, nil},
		{"salamander", "salamander", "", false, []int{8 << 20}},
		{"gecko hopping through proxy", "gecko", "443-444", true, []int{8 << 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pc := &hysteriaBufferConn{}
			d := &hysteriaBufferDialer{pc: pc}
			if tc.wrapped {
				d.pc = NewPacketConn(pc, NewDirect())
			}
			h, err := NewHysteria2(Hysteria2Option{
				BasicOption:  BasicOption{DialerForAPI: d},
				Server:       "192.0.2.1",
				Port:         443,
				Ports:        tc.ports,
				Obfs:         tc.obfs,
				ObfsPassword: "password",
			})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			got, err := h.dialer.ListenPacket(t.Context(), "udp", "", netip.MustParseAddrPort("192.0.2.1:443"))
			if err != nil || got != d.pc {
				t.Fatalf("ListenPacket returned %T, %v, want original %T and nil", got, err, d.pc)
			}
			if !slices.Equal(pc.read, tc.want) || !slices.Equal(pc.write, tc.want) {
				t.Fatalf("read = %v, write = %v, want %v each", pc.read, pc.write, tc.want)
			}
		})
	}
}

func TestHysteriaPacketBuffers(t *testing.T) {
	for _, tc := range []struct {
		name, obfs string
		want       []int
	}{
		{"plain", "", nil},
		{"xplus", "password", []int{8 << 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &hysteriaBufferDialer{}
			h, err := NewHysteria(HysteriaOption{
				BasicOption: BasicOption{DialerForAPI: d},
				Server:      "192.0.2.1",
				Port:        443,
				Ports:       "443-444",
				Obfs:        tc.obfs,
				Up:          "10 Mbps",
				Down:        "10 Mbps",
			})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			listener := h.genHdc(t.Context())
			for _, port := range []int{443, 444} {
				pc := &hysteriaBufferConn{}
				d.pc = pc
				got, err := listener.ListenPacket(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: port})
				if err != nil || got != pc {
					t.Fatalf("ListenPacket returned %T, %v, want original conn and nil", got, err)
				}
				if !slices.Equal(pc.read, tc.want) || !slices.Equal(pc.write, tc.want) {
					t.Fatalf("port %d: read = %v, write = %v, want %v each", port, pc.read, pc.write, tc.want)
				}
			}
		})
	}
}
