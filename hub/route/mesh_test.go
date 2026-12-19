package route

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/adapter/outbound"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/tunnel"

	"github.com/metacubex/chi"
	"github.com/metacubex/http/httptest"
)

type fakeMesh struct {
	*outbound.Base
	status   outbound.MeshStatus
	started  bool
	loginErr error
}

func (m *fakeMesh) StartMesh()                                     { m.started = true }
func (m *fakeMesh) MeshStatus(context.Context) outbound.MeshStatus { return m.status }
func (m *fakeMesh) MeshLogin(context.Context) (string, error)      { return m.status.LoginURL, m.loginErr }

func TestMeshRouter(t *testing.T) {
	const url = "https://example.com/login"
	a := &fakeMesh{Base: outbound.NewBase(outbound.BaseOption{Name: "mesh:a1", Type: C.Tailscale}), status: outbound.MeshStatus{State: outbound.MeshNeedsLogin, LoginURL: url}}
	b := &fakeMesh{Base: outbound.NewBase(outbound.BaseOption{Name: "mesh:b2", Type: C.ZeroTier}), status: outbound.MeshStatus{State: outbound.MeshOnline, NodeID: "123", Addresses: []string{"10.0.0.1/24"}, NetworkName: "office", PeerCount: 2}, loginErr: outbound.ErrMeshNoLogin}
	proxies := map[string]C.Proxy{
		b.Name(): adapter.NewProxy(b),
		a.Name(): adapter.NewProxy(outbound.NewAutoCloseProxyAdapter(a)),
		"DIRECT": adapter.NewProxy(outbound.NewDirect()),
	}
	old, providers := tunnel.UpdateProxies(proxies, tunnel.Providers())
	defer tunnel.UpdateProxies(old, providers)
	r := chi.NewRouter()
	r.Mount("/mesh", meshRouter())
	check := func(method, path string, code int, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if want == "" {
			return
		}
		var gotJSON, wantJSON any
		if json.Unmarshal(w.Body.Bytes(), &gotJSON) != nil || json.Unmarshal([]byte(want), &wantJSON) != nil || !reflect.DeepEqual(gotJSON, wantJSON) {
			t.Errorf("%s: got %s, want %s", path, w.Body, want)
		}
	}
	check("GET", "/mesh", 200, `{"mesh":[
 {"name":"mesh:a1","type":"Tailscale","state":"needs-login","loginUrl":"https://example.com/login"},
 {"name":"mesh:b2","type":"ZeroTier","state":"online","nodeId":"123","addresses":["10.0.0.1/24"],"networkName":"office","peerCount":2}
 ]}`)
	check("POST", "/mesh/start", 204, "")
	if !a.started || !b.started {
		t.Fatal("did not start both mesh outbounds")
	}
	check("POST", "/mesh/mesh%3Aa1/login", 200, `{"url":"https://example.com/login"}`)
	check("POST", "/mesh/missing/login", 404, `{"message":"Resource not found"}`)
	check("POST", "/mesh/DIRECT/login", 404, `{"message":"Resource not found"}`)
	check("POST", "/mesh/mesh:b2/login", 400, `{"message":"this network asks for no sign-in"}`)
	b.loginErr = errors.New("unavailable")
	check("POST", "/mesh/mesh:b2/login", 503, `{"message":"unavailable"}`)
	tunnel.UpdateProxies(map[string]C.Proxy{}, providers)
	check("GET", "/mesh", 200, `{"mesh":[]}`)
}
