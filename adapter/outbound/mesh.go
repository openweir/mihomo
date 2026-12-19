package outbound

import (
	"context"
	"errors"
	"net/netip"
)

type MeshState string

const (
	MeshStarting   MeshState = "starting"
	MeshNeedsLogin MeshState = "needs-login"
	MeshWaiting    MeshState = "waiting"
	MeshOnline     MeshState = "online"
	MeshFailed     MeshState = "failed"
)

type MeshStatus struct {
	State       MeshState `json:"state"`
	Error       string    `json:"error,omitempty"`
	LoginURL    string    `json:"loginUrl,omitempty"`
	NodeID      string    `json:"nodeId,omitempty"`
	NetworkName string    `json:"networkName,omitempty"`
	Addresses   []string  `json:"addresses,omitempty"`
	PeerCount   int       `json:"peerCount,omitempty"`
}

type Mesh interface {
	// StartMesh starts joining in the background, as the first connection would, and returns at once.
	StartMesh()
	MeshStatus(ctx context.Context) MeshStatus
	// MeshLogin returns the URL that signs this device in, starting the sign-in where the network needs one.
	MeshLogin(ctx context.Context) (string, error)
}

var ErrMeshNoLogin = errors.New("this network asks for no sign-in")

func hostPrefix(address netip.Addr) string {
	return netip.PrefixFrom(address, address.BitLen()).String()
}

func meshFailed(err error) MeshStatus {
	return MeshStatus{State: MeshFailed, Error: err.Error()}
}
