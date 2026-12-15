package ai

import (
	"net/http"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
)

func TestHTTPClientFollowsNetcfgProxyChanges(t *testing.T) {
	t.Cleanup(func() {
		netcfg.Set(netcfg.DefaultConfig())
	})

	// 1. 远端 URL 在相同代理配置下复用同一连接池 transport
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	c1 := newHTTPClient("https://api.openai.com/v1/chat/completions", 5*time.Second)
	c2 := newHTTPClient("https://api.openai.com/v1/chat/completions", 5*time.Second)
	if c1.Transport != c2.Transport {
		t.Fatal("相同代理配置下远端 AI 请求应复用同一 Transport 连接池")
	}
	tr1 := c1.Transport.(*http.Transport)
	if tr1.Proxy != nil {
		t.Fatal("direct 模式下远端 Transport.Proxy 应为 nil")
	}

	// 2. 切换到自定义 HTTP 代理后应立即重建远端 Transport，无需重启
	netcfg.Set(netcfg.ProxyConfig{
		Mode:     netcfg.ModeCustom,
		Address:  "http://127.0.0.1:7890",
		Username: "aiuser",
		Password: "aipass",
	})
	c3 := newHTTPClient("https://api.openai.com/v1/chat/completions", 5*time.Second)
	if c3.Transport == c1.Transport {
		t.Fatal("代理配置变更后远端 AI Transport 应即时刷新")
	}
	tr3 := c3.Transport.(*http.Transport)
	req, _ := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions", nil)
	if tr3.Proxy == nil {
		t.Fatal("custom HTTP 代理模式下 Transport.Proxy 不应为 nil")
	}
	pu, err := tr3.Proxy(req)
	if err != nil || pu == nil || pu.Host != "127.0.0.1:7890" || pu.User.Username() != "aiuser" {
		t.Fatalf("custom HTTP 代理未生效: u=%v err=%v", pu, err)
	}

	// 3. 本地回环地址（如 Ollama）始终走独立回环直连 Transport
	localClient := newHTTPClient("http://127.0.0.1:11434/v1/chat/completions", 5*time.Second)
	if localClient.Transport == c3.Transport {
		t.Fatal("本地回环 AI 请求不应复用远端代理 Transport")
	}
	localTr := localClient.Transport.(*http.Transport)
	if localTr.Proxy != nil {
		t.Fatal("本地回环 AI Transport 必须强制直连")
	}
}
