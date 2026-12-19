package outboundgroup

import (
	"testing"

	C "github.com/metacubex/mihomo/constant"

	"github.com/stretchr/testify/require"
)

type fallbackTestProxy struct {
	C.Proxy
	name  string
	alive bool
}

func (p *fallbackTestProxy) Name() string                { return p.name }
func (p *fallbackTestProxy) AliveForTestUrl(string) bool { return p.alive }

func TestFallbackSelection(t *testing.T) {
	proxies := []C.Proxy{
		&fallbackTestProxy{name: "down"},
		&fallbackTestProxy{name: "first", alive: true},
		&fallbackTestProxy{name: "dead"},
		&fallbackTestProxy{name: "second", alive: true},
	}
	for _, tc := range []struct {
		selected, wantProxy, wantSelected string
	}{
		{"missing", "first", "missing"},
		{"dead", "first", ""},
		{"second", "second", "second"},
	} {
		t.Run(tc.selected, func(t *testing.T) {
			f := &Fallback{GroupBase: &GroupBase{providerProxies: proxies}}
			f.ForceSet(tc.selected)
			require.Equal(t, tc.wantProxy, f.Now())
			require.Equal(t, tc.wantSelected, f.selected)
		})
	}
}

func TestFallbackSelectionAppearsLater(t *testing.T) {
	f := &Fallback{GroupBase: &GroupBase{providerProxies: []C.Proxy{
		&fallbackTestProxy{name: "first", alive: true},
	}}}
	f.ForceSet("later")
	require.Equal(t, "first", f.Now())

	f.providerProxies = append(f.providerProxies, &fallbackTestProxy{name: "later", alive: true})
	require.Equal(t, "later", f.Now())
}
