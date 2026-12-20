//go:build !no_easytier

package outbound

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corehost "github.com/easytier/easytier/easytier-go"
)

func TestEasyTierMeshStatusNotRunning(t *testing.T) {
	for _, instance := range []*corehost.Instance{nil, {}} {
		e := &EasyTier{instance: instance}
		want := MeshStatus{State: MeshStarting}
		if got := e.MeshStatus(context.Background()); !reflect.DeepEqual(got, want) {
			t.Errorf("instance %p: got %+v, want %+v", instance, got, want)
		}
	}
	e := &EasyTier{startErr: errors.New("start failed")}
	want := MeshStatus{State: MeshFailed, Error: e.startErr.Error()}
	if got := e.MeshStatus(context.Background()); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestDescribeEasyTier(t *testing.T) {
	const address = "10.144.144.5/24"
	for _, c := range []struct {
		name    string
		address string
		routes  []*corehost.Route
		want    MeshStatus
	}{
		{"no address", "", []*corehost.Route{{}}, MeshStatus{State: MeshStarting}},
		{"no routes", address, nil, MeshStatus{State: MeshStarting, Addresses: []string{address}}},
		{"nil routes only", address, []*corehost.Route{nil}, MeshStatus{State: MeshStarting, Addresses: []string{address}}},
		{"one route", address, []*corehost.Route{{}}, MeshStatus{State: MeshOnline, Addresses: []string{address}, PeerCount: 1}},
		{"mixed routes", address, []*corehost.Route{{}, nil, {}}, MeshStatus{State: MeshOnline, Addresses: []string{address}, PeerCount: 2}},
	} {
		if got := describeEasyTier(c.address, c.routes); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
