package socks

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"

	"github.com/metacubex/mihomo/adapter/inbound"
	N "github.com/metacubex/mihomo/common/net"
	"github.com/metacubex/mihomo/common/sockopt"
	"github.com/metacubex/mihomo/component/auth"
	C "github.com/metacubex/mihomo/constant"
	authStore "github.com/metacubex/mihomo/listener/auth"
	LC "github.com/metacubex/mihomo/listener/config"
	"github.com/metacubex/mihomo/log"
	"github.com/metacubex/mihomo/transport/socks5"
)

type UDPListener struct {
	packetConn net.PacketConn
	addr       string
	closed     bool
}

// RawAddress implements C.Listener
func (l *UDPListener) RawAddress() string {
	return l.addr
}

// Address implements C.Listener
func (l *UDPListener) Address() string {
	return l.packetConn.LocalAddr().String()
}

// Close implements C.Listener
func (l *UDPListener) Close() error {
	l.closed = true
	return l.packetConn.Close()
}

func NewUDP(addr string, tunnel C.Tunnel, additions ...inbound.Addition) (*UDPListener, error) {
	return NewUDPWithConfig(defaultConfig(addr), inbound.NewListenConfig(), tunnel, additions...)
}

func NewUDPWithConfig(config LC.AuthServer, lc C.InboundListenConfig, tunnel C.Tunnel, additions ...inbound.Addition) (*UDPListener, error) {
	isDefault := config.AuthStore == authStore.Default
	if len(additions) == 0 {
		isDefault = true
		additions = []inbound.Addition{
			inbound.WithInName("DEFAULT-SOCKS"),
			inbound.WithSpecialRules(""),
		}
	}
	l, err := lc.ListenPacket(context.Background(), "udp", config.Listen)
	if err != nil {
		return nil, err
	}

	if err := sockopt.UDPReuseaddr(l); err != nil {
		log.Warnln("Failed to Reuse UDP Address: %s", err)
	}

	sl := &UDPListener{
		packetConn: l,
		addr:       config.Listen,
	}
	conn := N.NewEnhancePacketConn(l)
	go func() {
		for {
			data, put, remoteAddr, err := conn.WaitReadFrom()
			if err != nil {
				if put != nil {
					put()
				}
				if sl.closed {
					break
				}
				continue
			}
			if !allowUDP(config.AuthStore, isDefault, remoteAddr) {
				if put != nil {
					put()
				}
				continue
			}
			handleSocksUDP(l, tunnel, data, put, remoteAddr, additions...)
		}
	}()

	return sl, nil
}

func allowUDP(store auth.AuthStore, isDefault bool, addr net.Addr) bool {
	if isDefault && !inbound.IsRemoteAddrDisAllowed(addr) { // only apply on default listener
		return false
	}
	authenticator := store.Authenticator()
	if authenticator == nil {
		return true
	}
	if isDefault && inbound.SkipAuthRemoteAddr(addr) {
		return true
	}
	return hasAssociation(store, authenticator, addr)
}

func handleSocksUDP(pc net.PacketConn, tunnel C.Tunnel, buf []byte, put func(), addr net.Addr, additions ...inbound.Addition) {
	target, payload, err := socks5.DecodeUDPPacket(buf)
	if err != nil {
		// Unresolved UDP packet, return buffer to the pool
		if put != nil {
			put()
		}
		return
	}
	packet := &packet{
		pc:      pc,
		rAddr:   addr,
		payload: payload,
		put:     put,
	}
	tunnel.HandleUDPPacket(inbound.NewPacket(target, packet, C.SOCKS5, additions...))
}

type associationKey struct {
	store auth.AuthStore
	ip    netip.Addr
}

// association is the login of a TCP connection that holds a UDP association.
type association struct {
	user string
	pass string
}

var (
	associationsMu sync.RWMutex
	associations   = make(map[associationKey][]*association)
)

// addAssociation lets the client at addr send UDP packets to the listeners of store until remove is called.
func addAssociation(store auth.AuthStore, addr net.Addr, a *association) (remove func()) {
	key := associationKey{store: store, ip: clientIP(addr)}
	associationsMu.Lock()
	defer associationsMu.Unlock()
	associations[key] = append(associations[key], a)
	return func() {
		associationsMu.Lock()
		defer associationsMu.Unlock()
		rest := slices.DeleteFunc(associations[key], func(other *association) bool { return other == a })
		if len(rest) == 0 {
			delete(associations, key)
			return
		}
		associations[key] = rest
	}
}

// hasAssociation verifies each login again, so a reload that keeps the login keeps the association
// and one that changes the password ends it.
func hasAssociation(store auth.AuthStore, authenticator auth.Authenticator, addr net.Addr) bool {
	key := associationKey{store: store, ip: clientIP(addr)}
	associationsMu.RLock()
	defer associationsMu.RUnlock()
	return key.ip.IsValid() && slices.ContainsFunc(associations[key], func(a *association) bool {
		return authenticator.Verify(a.user, a.pass)
	})
}

// clientIP drops the zone, which is an interface name on TCP addresses and can be an index on UDP ones.
func clientIP(addr net.Addr) netip.Addr {
	m := C.Metadata{}
	if err := m.SetRemoteAddr(addr); err != nil {
		return netip.Addr{}
	}
	return m.AddrPort().Addr().WithZone("")
}
