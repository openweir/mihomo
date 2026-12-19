//go:build with_gvisor && !no_tailscale

package outbound

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/metacubex/tailscale/ipn/ipnstate"
	"github.com/metacubex/tailscale/types/key"
)

func TestDescribeTailscale(t *testing.T) {
	const url = "https://login.tailscale.com/a/1"
	for state, want := range map[string]MeshStatus{
		"Starting":         {State: MeshStarting},
		"NeedsLogin":       {State: MeshNeedsLogin, LoginURL: url},
		"NeedsMachineAuth": {State: MeshWaiting},
		"Stopped":          {State: MeshFailed, Error: "Tailscale stopped"},
	} {
		if got := describeTailscale(&ipnstate.Status{BackendState: state, AuthURL: url}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", state, got, want)
		}
	}
	got := describeTailscale(&ipnstate.Status{
		BackendState:   "Running",
		TailscaleIPs:   []netip.Addr{netip.MustParseAddr("100.101.102.103"), netip.MustParseAddr("fd7a:115c:a1e0::1")},
		Peer:           map[key.NodePublic]*ipnstate.PeerStatus{key.NewNode().Public(): {Online: true}, key.NewNode().Public(): {}},
		CurrentTailnet: &ipnstate.TailnetStatus{Name: "example.ts.net"},
	})
	want := MeshStatus{State: MeshOnline, Addresses: []string{"100.101.102.103/32", "fd7a:115c:a1e0::1/128"}, PeerCount: 1, NetworkName: "example.ts.net"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("running: got %+v, want %+v", got, want)
	}
}
