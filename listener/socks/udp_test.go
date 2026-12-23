package socks

import (
	"context"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter/inbound"
	"github.com/metacubex/mihomo/component/auth"
	C "github.com/metacubex/mihomo/constant"
	authStore "github.com/metacubex/mihomo/listener/auth"
	LC "github.com/metacubex/mihomo/listener/config"
	"github.com/metacubex/mihomo/transport/socks5"

	"github.com/stretchr/testify/require"
)

const testTimeout = 10 * time.Second

var (
	testTarget = socks5.ParseAddr("192.0.2.1:53")
	testUser   = &socks5.User{Username: "user", Password: "pass"}
)

func testAuthenticator(user, pass string) auth.Authenticator {
	return auth.NewAuthenticator([]auth.AuthUser{{User: user, Pass: pass}})
}

type testTunnel struct {
	conns   chan net.Conn
	packets chan string
}

func (t *testTunnel) HandleTCPConn(conn net.Conn, _ *C.Metadata) {
	defer conn.Close()
	t.conns <- conn
	_, _ = io.Copy(io.Discard, conn)
}

func (t *testTunnel) HandleUDPPacket(packet C.UDPPacket, _ *C.Metadata) {
	t.packets <- string(packet.Data())
	packet.Drop()
}

func (t *testTunnel) NatTable() C.NatTable {
	return nil
}

// testListenConfig reports each read of the UDP socket. The listener reads again only after it has handled a packet,
// so a dropped packet is known without waiting for a timeout.
type testListenConfig struct {
	C.InboundListenConfig
	reads chan struct{}
}

func (l testListenConfig) ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error) {
	pc, err := l.InboundListenConfig.ListenPacket(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &testPacketConn{PacketConn: pc, reads: l.reads}, nil
}

// remoteListenConfig makes each client look like one at addr.
type remoteListenConfig struct {
	C.InboundListenConfig
	addr net.Addr
}

func (l remoteListenConfig) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	listener, err := l.InboundListenConfig.Listen(ctx, network, address)
	return remoteListener{Listener: listener, addr: l.addr}, err
}

type remoteListener struct {
	net.Listener
	addr net.Addr
}

func (l remoteListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return testPipeConn{Conn: conn, addr: l.addr}, nil
}

type testPacketConn struct {
	net.PacketConn
	reads chan struct{}
}

func (c *testPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	select {
	case c.reads <- struct{}{}:
	default: // the socket was closed
	}
	return c.PacketConn.ReadFrom(b)
}

type testServer struct {
	t      *testing.T
	tunnel *testTunnel
	reads  chan struct{}
	tcp    *Listener
	udp    *UDPListener
	client net.Conn
}

func newTestServer(t *testing.T, store auth.AuthStore, additions ...inbound.Addition) *testServer {
	t.Helper()
	s := &testServer{
		t:      t,
		tunnel: &testTunnel{conns: make(chan net.Conn, 1), packets: make(chan string, 1)},
		reads:  make(chan struct{}, 1),
	}
	config := LC.AuthServer{Enable: true, Listen: "127.0.0.1:0", AuthStore: store}
	lc := testListenConfig{InboundListenConfig: inbound.NewListenConfig(), reads: s.reads}

	var err error
	s.tcp, err = NewWithConfig(config, lc, s.tunnel, additions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.tcp.Close() })
	s.udp, err = NewUDPWithConfig(config, lc, s.tunnel, additions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.udp.Close() })
	s.waitRead()

	s.client, err = net.Dial("udp", s.udp.Address())
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.client.Close() })
	return s
}

func newTestUserServer(t *testing.T, store auth.AuthStore) *testServer {
	t.Helper()
	return newTestServer(t, store, inbound.WithInName("test"))
}

func (s *testServer) waitRead() {
	s.t.Helper()
	select {
	case <-s.reads:
	case <-time.After(testTimeout):
		require.FailNow(s.t, "the listener does not read")
	}
}

// relays sends a packet and reports whether it reached the tunnel.
func (s *testServer) relays() bool {
	s.t.Helper()
	packet, err := socks5.EncodeUDPPacket(testTarget, []byte(s.t.Name()))
	require.NoError(s.t, err)
	_, err = s.client.Write(packet)
	require.NoError(s.t, err)
	s.waitRead()
	select {
	case payload := <-s.tunnel.packets:
		require.Equal(s.t, s.t.Name(), payload)
		return true
	default:
		return false
	}
}

func (s *testServer) request(command socks5.Command, user *socks5.User) (*net.TCPConn, error) {
	s.t.Helper()
	conn, err := net.Dial("tcp", s.tcp.Address())
	require.NoError(s.t, err)
	s.t.Cleanup(func() { _ = conn.Close() })
	require.NoError(s.t, conn.SetDeadline(time.Now().Add(testTimeout)))
	_, err = socks5.ClientHandshake(conn, testTarget, command, user)
	return conn.(*net.TCPConn), err
}

func (s *testServer) associate(user *socks5.User) *net.TCPConn {
	s.t.Helper()
	conn, err := s.request(socks5.CmdUDPAssociate, user)
	require.NoError(s.t, err)
	return conn
}

// hangUp ends the client's side and waits until the server has closed its own.
func (s *testServer) hangUp(conn *net.TCPConn) {
	s.t.Helper()
	require.NoError(s.t, conn.CloseWrite())
	_, err := conn.Read(make([]byte, 1))
	require.ErrorIs(s.t, err, io.EOF)
}

func setAccessRules(t *testing.T, skipAuth, allowed, denied []netip.Prefix) {
	oldSkipAuth, oldAllowed, oldDenied := inbound.SkipAuthPrefixes(), inbound.AllowedIPs(), inbound.DisAllowedIPs()
	t.Cleanup(func() { inbound.SetAccessRules(oldSkipAuth, oldAllowed, oldDenied) })
	inbound.SetAccessRules(skipAuth, allowed, denied)
}

func setDefaultAuthenticator(t *testing.T, authenticator auth.Authenticator) {
	old := authStore.Default.Authenticator()
	t.Cleanup(func() { authStore.Default.SetAuthenticator(old) })
	authStore.Default.SetAuthenticator(authenticator)
}

func TestUDPWithoutAuthenticator(t *testing.T) {
	for name, store := range map[string]auth.AuthStore{
		"nil store":   authStore.Nil,
		"empty store": authStore.NewAuthStore(nil),
	} {
		t.Run(name, func(t *testing.T) {
			require.True(t, newTestUserServer(t, store).relays())
		})
	}
}

func TestUDPWithoutAuthenticatorAllocatesNothing(t *testing.T) {
	setDefaultAuthenticator(t, nil)
	setAccessRules(t, nil, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}, nil)
	var addr net.Addr = &net.UDPAddr{IP: net.IPv4(1, 2, 3, 4), Port: 1000}
	require.Zero(t, testing.AllocsPerRun(100, func() { allowUDP(authStore.Default, true, addr) }))
	require.Zero(t, testing.AllocsPerRun(100, func() { allowUDP(authStore.Nil, false, addr) }))
}

func TestUDPNeedsAssociation(t *testing.T) {
	store := authStore.NewAuthStore(testAuthenticator("user", "pass"))
	s := newTestUserServer(t, store)
	require.False(t, s.relays())

	first := s.associate(testUser)
	require.True(t, s.relays())
	second := s.associate(testUser)
	s.hangUp(first)
	require.True(t, s.relays(), "the other association is still open")
	s.hangUp(second)
	require.False(t, s.relays())

	associationsMu.RLock()
	defer associationsMu.RUnlock()
	require.NotContains(t, associations, associationKey{store: store, ip: netip.MustParseAddr("127.0.0.1")})
}

func TestUDPAssociationOnDefaultListeners(t *testing.T) {
	setDefaultAuthenticator(t, testAuthenticator("user", "pass"))
	setAccessRules(t, nil, []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, nil)
	tunnel := &testTunnel{packets: make(chan string, 1)}
	tcp, err := New("127.0.0.1:0", tunnel)
	require.NoError(t, err)
	defer tcp.Close()
	udp, err := NewUDP("127.0.0.1:0", tunnel)
	require.NoError(t, err)
	defer udp.Close()

	conn, err := net.Dial("tcp", tcp.Address())
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(testTimeout)))
	_, err = socks5.ClientHandshake(conn, testTarget, socks5.CmdUDPAssociate, testUser)
	require.NoError(t, err)

	client, err := net.Dial("udp", udp.Address())
	require.NoError(t, err)
	defer client.Close()
	packet, err := socks5.EncodeUDPPacket(testTarget, []byte("payload"))
	require.NoError(t, err)
	_, err = client.Write(packet)
	require.NoError(t, err)
	select {
	case payload := <-tunnel.packets:
		require.Equal(t, "payload", payload)
	case <-time.After(testTimeout):
		require.FailNow(t, "the packet did not reach the tunnel")
	}
}

type testPipeConn struct {
	net.Conn
	addr net.Addr
}

func (c testPipeConn) LocalAddr() net.Addr  { return c.addr }
func (c testPipeConn) RemoteAddr() net.Addr { return c.addr }

func TestUDPAssociationExistsBeforeReply(t *testing.T) {
	authenticator := testAuthenticator("user", "pass")
	store := authStore.NewAuthStore(authenticator)
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	client, server := net.Pipe()
	defer client.Close()
	require.NoError(t, client.SetDeadline(time.Now().Add(testTimeout)))
	go HandleSocks5(testPipeConn{Conn: server, addr: addr}, &testTunnel{}, store)

	for _, step := range []struct {
		request []byte
		answer  int
	}{
		{[]byte{5, 1, 2}, 2},
		{[]byte("\x01\x04user\x04pass"), 2},
		{append([]byte{5, socks5.CmdUDPAssociate, 0}, testTarget...), 1}, // the server is still writing the rest
	} {
		_, err := client.Write(step.request)
		require.NoError(t, err)
		_, err = io.ReadFull(client, make([]byte, step.answer))
		require.NoError(t, err)
	}
	require.True(t, hasAssociation(store, authenticator, addr))
}

func TestUDPAssociationEndsWithItsListener(t *testing.T) {
	authenticator := testAuthenticator("user", "pass")
	store := authStore.NewAuthStore(authenticator)
	addr := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 1000}
	config := LC.AuthServer{Enable: true, Listen: "127.0.0.1:0", AuthStore: store}
	lc := remoteListenConfig{InboundListenConfig: inbound.NewListenConfig(), addr: addr}
	tcp, err := NewWithConfig(config, lc, &testTunnel{}, inbound.WithInName("test"))
	require.NoError(t, err)

	conn, err := net.Dial("tcp", tcp.Address())
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(testTimeout)))
	_, err = socks5.ClientHandshake(conn, testTarget, socks5.CmdUDPAssociate, testUser)
	require.NoError(t, err)
	require.True(t, hasAssociation(store, authenticator, addr))
	require.NoError(t, tcp.Close())
	require.Eventually(t, func() bool { return !hasAssociation(store, authenticator, addr) }, testTimeout, time.Millisecond)
}

func TestUDPRefusedLogin(t *testing.T) {
	s := newTestUserServer(t, authStore.NewAuthStore(testAuthenticator("user", "pass")))
	for name, user := range map[string]*socks5.User{
		"wrong password": {Username: "user", Password: "wrong"},
		"unknown user":   {Username: "other", Password: "pass"},
		"no login":       nil,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.request(socks5.CmdUDPAssociate, user)
			require.Error(t, err)
			require.False(t, s.relays())
		})
	}
}

func TestUDPIgnoresConnectLogin(t *testing.T) {
	s := newTestUserServer(t, authStore.NewAuthStore(testAuthenticator("user", "pass")))
	_, err := s.request(socks5.CmdConnect, testUser)
	require.NoError(t, err)
	select {
	case <-s.tunnel.conns:
	case <-time.After(testTimeout):
		require.FailNow(t, "the connection did not reach the tunnel")
	}
	require.False(t, s.relays())
}

func TestUDPAssociationOfOtherStore(t *testing.T) {
	s := newTestUserServer(t, authStore.NewAuthStore(testAuthenticator("user", "pass")))
	other := newTestUserServer(t, authStore.NewAuthStore(testAuthenticator("user", "pass")))
	other.associate(testUser)
	require.True(t, other.relays())
	require.False(t, s.relays())
}

func TestUDPAuthenticatorChange(t *testing.T) {
	store := authStore.NewAuthStore(nil)
	s := newTestUserServer(t, store)
	s.associate(nil)
	s.associate(testUser)
	require.True(t, s.relays())

	store.SetAuthenticator(testAuthenticator("user", "pass"))
	require.False(t, s.relays(), "the associations were opened without a check of the login")
	s.associate(testUser)
	require.True(t, s.relays())

	store.SetAuthenticator(testAuthenticator("user", "pass"))
	require.True(t, s.relays(), "the login is still valid")
	store.SetAuthenticator(testAuthenticator("user", "changed"))
	require.False(t, s.relays(), "the password has changed")
	store.SetAuthenticator(testAuthenticator("other", "pass"))
	require.False(t, s.relays(), "the user is gone")
	store.SetAuthenticator(nil)
	require.True(t, s.relays())
}

func TestUDPDefaultListenerAccessRules(t *testing.T) {
	loopback := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	other := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	setDefaultAuthenticator(t, nil)

	for _, test := range []struct {
		name          string
		additions     []inbound.Addition
		authenticator auth.Authenticator
		skipAuth      []netip.Prefix
		allowed       []netip.Prefix
		denied        []netip.Prefix
		want          bool
	}{
		{name: "allowed", allowed: loopback, want: true},
		{name: "not allowed", allowed: other},
		{name: "disallowed", allowed: loopback, denied: loopback},
		{name: "disallowed with skip-auth", authenticator: testAuthenticator("user", "pass"), skipAuth: loopback, allowed: loopback, denied: loopback},
		{name: "login needed", authenticator: testAuthenticator("user", "pass"), skipAuth: other, allowed: loopback},
		{name: "skip-auth", authenticator: testAuthenticator("user", "pass"), skipAuth: loopback, allowed: loopback, want: true},
		{name: "named listener disallowed", additions: []inbound.Addition{inbound.WithInName("test")}, allowed: loopback, denied: loopback},
	} {
		t.Run(test.name, func(t *testing.T) {
			setDefaultAuthenticator(t, test.authenticator)
			setAccessRules(t, test.skipAuth, test.allowed, test.denied)
			require.Equal(t, test.want, newTestServer(t, authStore.Default, test.additions...).relays())
		})
	}
}

func TestUDPUserListenerIgnoresAccessRules(t *testing.T) {
	loopback := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	setAccessRules(t, loopback, nil, loopback)
	s := newTestUserServer(t, authStore.NewAuthStore(testAuthenticator("user", "pass")))
	require.False(t, s.relays())
	s.associate(testUser)
	require.True(t, s.relays())
}

func TestUDPAssociationClientIP(t *testing.T) {
	authenticator := testAuthenticator("user", "pass")
	store := authStore.NewAuthStore(authenticator)
	for _, test := range []struct {
		tcp, udp string
		want     bool
	}{
		{"1.2.3.4:1000", "1.2.3.4:2000", true},
		{"1.2.3.4:1000", "[::ffff:1.2.3.4]:2000", true},
		{"[::ffff:1.2.3.4]:1000", "1.2.3.4:2000", true},
		{"[fe80::1%en0]:1000", "[fe80::1%4]:2000", true},
		{"1.2.3.4:1000", "1.2.3.5:1000", false},
		{"[2001:db8::1]:1000", "[2001:db8::2]:1000", false},
	} {
		t.Run(test.tcp+" "+test.udp, func(t *testing.T) {
			tcpAddr := net.TCPAddrFromAddrPort(netip.MustParseAddrPort(test.tcp))
			udpAddr := net.UDPAddrFromAddrPort(netip.MustParseAddrPort(test.udp))
			remove := addAssociation(store, tcpAddr, &association{user: "user", pass: "pass"})
			require.Equal(t, test.want, hasAssociation(store, authenticator, udpAddr))
			remove()
			require.False(t, hasAssociation(store, authenticator, udpAddr))
		})
	}
}
