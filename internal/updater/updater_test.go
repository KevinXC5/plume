package updater

import (
	"net/http"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.2.0", "v0.1.0", 1},
		{"0.1.0", "0.1.0-dev", 1},
		{"v0.1.0", "0.1.0", 0},
		{"0.1.0", "0.2.0", -1},
		{"1.0.0-beta.2", "1.0.0-beta.1", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestBuildTransportsFollowsProxyModes(t *testing.T) {
	t.Cleanup(func() { netcfg.Set(netcfg.DefaultConfig()) })
	target := "https://api.github.com/repos/KevinXC5/plume/releases/latest"

	// direct 模式：仅返回 1 条直连路由
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	trs := buildTransports(target, 5*time.Second)
	if len(trs) != 1 || trs[0].Proxy != nil {
		t.Fatalf("direct 模式应仅返回直连 transport，实际数量=%d proxySet=%v", len(trs), trs[0].Proxy != nil)
	}

	// custom 模式：返回自定义代理 transport
	netcfg.Set(netcfg.ProxyConfig{
		Mode:    netcfg.ModeCustom,
		Address: "http://127.0.0.1:7890",
	})
	trs = buildTransports(target, 5*time.Second)
	if len(trs) != 1 || trs[0].Proxy == nil {
		t.Fatalf("custom 模式应返回自定义代理 transport，实际数量=%d", len(trs))
	}
	req, _ := http.NewRequest(http.MethodGet, target, nil)
	pu, err := trs[0].Proxy(req)
	if err != nil || pu == nil || pu.Host != "127.0.0.1:7890" {
		t.Fatalf("custom 代理路由异常: u=%v err=%v", pu, err)
	}

	// system 模式：返回 [system-proxy, direct] 两条回退路由
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeSystem})
	trs = buildTransports(target, 5*time.Second)
	if len(trs) != 2 {
		t.Fatalf("system 模式应返回系统代理+直连双路由，实际=%d", len(trs))
	}

	// 回环地址：即便在 custom 模式下也仅直连
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeCustom, Address: "http://127.0.0.1:7890"})
	trs = buildTransports("http://127.0.0.1:8080/releases", 5*time.Second)
	if len(trs) != 1 || trs[0].Proxy != nil {
		t.Fatalf("回环地址应仅直连，实际数量=%d", len(trs))
	}
}
