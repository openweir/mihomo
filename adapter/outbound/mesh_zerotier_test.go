//go:build !no_zerotier

package outbound

import (
	"errors"
	"net/netip"
	"reflect"
	"testing"

	ZT "github.com/metacubex/zerotier-go"
)

func TestDescribeZeroTier(t *testing.T) {
	const url = "https://my.zerotier.com/sso"
	denied := errors.New("ZeroTier network access denied")
	missing := errors.New("ZeroTier network not found or controller unsupported")
	joined := zeroTierSnapshot{joined: true, peers: []ZT.PeerStatus{
		{Role: ZT.PeerRolePlanet, Paths: []ZT.PeerPath{{}}},
		{Role: ZT.PeerRoleLeaf, Paths: []ZT.PeerPath{{}}},
		{Role: ZT.PeerRoleLeaf},
	}}
	joined.config.Name = "office"
	joined.config.Assigned = append(joined.config.Assigned, netip.MustParsePrefix("10.147.17.5/24"))
	for _, c := range []struct {
		snapshot zeroTierSnapshot
		want     MeshStatus
	}{
		{zeroTierSnapshot{}, MeshStatus{State: MeshStarting}},
		{zeroTierSnapshot{authURL: url, networkErr: denied}, MeshStatus{State: MeshNeedsLogin, LoginURL: url}},
		{zeroTierSnapshot{networkErr: denied}, MeshStatus{State: MeshWaiting}},
		{zeroTierSnapshot{networkErr: missing}, MeshStatus{State: MeshFailed, Error: missing.Error()}},
		{joined, MeshStatus{State: MeshOnline, NetworkName: "office", Addresses: []string{"10.147.17.5/24"}, PeerCount: 1}},
	} {
		c.snapshot.nodeID = "a1b2c3d4e5"
		c.want.NodeID = c.snapshot.nodeID
		if got := describeZeroTier(c.snapshot); !reflect.DeepEqual(got, c.want) {
			t.Errorf("got %+v, want %+v", got, c.want)
		}
	}
	// A node that never started failed; one that started reports its network instead.
	failed := errors.New("bind: address in use")
	if got := describeZeroTier(zeroTierSnapshot{startErr: failed}); got.State != MeshFailed || got.Error != failed.Error() {
		t.Errorf("got %+v", got)
	}
	if got := describeZeroTier(zeroTierSnapshot{startErr: failed, nodeID: "a1b2c3d4e5", networkErr: denied}); got.State != MeshWaiting {
		t.Errorf("got %+v", got)
	}
}
