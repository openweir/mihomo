package route

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/metacubex/mihomo/adapter/outbound"
	"github.com/metacubex/mihomo/component/proxydialer"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/tunnel"

	"github.com/metacubex/chi"
	"github.com/metacubex/chi/render"
	"github.com/metacubex/http"
)

func meshRouter() http.Handler {
	r := chi.NewRouter()
	r.Get("/", getMesh)
	r.Post("/start", startMesh)
	r.Post("/{name}/login", loginMesh)
	return r
}

func meshAdapter(proxy C.Proxy) outbound.Mesh {
	if proxy == nil {
		return nil
	}
	mesh, _ := proxydialer.UnwrapAdapter(proxy.Adapter()).(outbound.Mesh)
	return mesh
}

type meshStatus struct {
	Name string `json:"name"`
	Type string `json:"type"`
	outbound.MeshStatus
}

func getMesh(w http.ResponseWriter, r *http.Request) {
	proxies := tunnel.Proxies()
	statuses := make([]*meshStatus, 0)
	var wait sync.WaitGroup
	for name, proxy := range proxies {
		mesh := meshAdapter(proxy)
		if mesh == nil {
			continue
		}
		status := &meshStatus{Name: name, Type: proxy.Adapter().Type().String()}
		statuses = append(statuses, status)
		wait.Add(1)
		go func() {
			defer wait.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			status.MeshStatus = mesh.MeshStatus(ctx)
		}()
	}
	wait.Wait()
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].Name < statuses[j].Name })
	render.JSON(w, r, render.M{"mesh": statuses})
}

func startMesh(w http.ResponseWriter, r *http.Request) {
	for _, proxy := range tunnel.Proxies() {
		if mesh := meshAdapter(proxy); mesh != nil {
			mesh.StartMesh()
		}
	}
	render.NoContent(w, r)
}

func loginMesh(w http.ResponseWriter, r *http.Request) {
	mesh := meshAdapter(tunnel.Proxies()[getEscapeParam(r, "name")])
	if mesh == nil {
		render.Status(r, http.StatusNotFound)
		render.JSON(w, r, ErrNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	url, err := mesh.MeshLogin(ctx)
	if err != nil {
		code := http.StatusServiceUnavailable
		if errors.Is(err, outbound.ErrMeshNoLogin) {
			code = http.StatusBadRequest
		}
		render.Status(r, code)
		render.JSON(w, r, newError(err.Error()))
		return
	}
	render.JSON(w, r, render.M{"url": url})
}
