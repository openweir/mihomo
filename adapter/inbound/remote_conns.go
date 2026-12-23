package inbound

import (
	"net"
	"sync"
)

// CloseRemoteConns makes Close of l also close the connections it accepted from other machines.
// Those from loopback addresses stay: the system proxy and this device's own programs use them.
func CloseRemoteConns(l net.Listener) net.Listener {
	return &remoteConnListener{Listener: l, conns: make(map[*remoteConn]struct{})}
}

type remoteConnListener struct {
	net.Listener
	mu    sync.Mutex
	conns map[*remoteConn]struct{} // nil once closed
}

func (l *remoteConnListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if addr, ok := conn.RemoteAddr().(*net.TCPAddr); ok && addr.IP.IsLoopback() {
		return conn, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conns == nil {
		_ = conn.Close()
		return nil, net.ErrClosed
	}
	c := &remoteConn{Conn: conn, listener: l}
	l.conns[c] = struct{}{}
	return c, nil
}

func (l *remoteConnListener) Close() error {
	err := l.Listener.Close()
	l.mu.Lock()
	conns := l.conns
	l.conns = nil
	l.mu.Unlock()
	for c := range conns {
		_ = c.Conn.Close()
	}
	return err
}

type remoteConn struct {
	net.Conn
	listener *remoteConnListener
}

func (c *remoteConn) Close() error {
	c.listener.mu.Lock()
	delete(c.listener.conns, c)
	c.listener.mu.Unlock()
	return c.Conn.Close()
}

func (c *remoteConn) Upstream() any {
	return c.Conn
}

func (c *remoteConn) ReaderReplaceable() bool {
	return true
}

func (c *remoteConn) WriterReplaceable() bool {
	return true
}
