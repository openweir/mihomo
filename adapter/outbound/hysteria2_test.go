package outbound

import (
	"testing"

	"github.com/metacubex/mihomo/common/structure"
	"github.com/metacubex/mihomo/common/yaml"
)

func TestHysteria2Bandwidth(t *testing.T) {
	decoder := structure.NewDecoder(structure.Option{TagName: "proxy", WeaklyTypedInput: true, KeyReplacer: structure.DefaultKeyReplacer})
	const mbps = 1_000_000 / 8
	for _, tc := range []struct {
		name     string
		config   string
		wantUp   uint64
		wantDown uint64
	}{
		{"omitted", "", 0, 100 * mbps},
		{"empty down", `down: ""`, 0, 100 * mbps},
		{"upload only", "up: 30 Mbps", 30 * mbps, 100 * mbps},
		{"integer zero", "down: 0", 0, 0},
		{"quoted zero", `down: "0"`, 0, 0},
		{"with units", `down: "50 Mbps"`, 0, 50 * mbps},
		{"without units", "up: 10\ndown: 50", 10 * mbps, 50 * mbps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mapping map[string]any
			if err := yaml.Unmarshal([]byte("name: hy2-test\nserver: 192.0.2.1\nport: 443\n"+tc.config), &mapping); err != nil {
				t.Fatal(err)
			}
			var option Hysteria2Option
			if err := decoder.Decode(mapping, &option); err != nil {
				t.Fatal(err)
			}
			up, down := option.bandwidth()
			if up != tc.wantUp || down != tc.wantDown {
				t.Fatalf("bandwidth = (%d, %d), want (%d, %d)", up, down, tc.wantUp, tc.wantDown)
			}
		})
	}
}
