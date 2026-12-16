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

	// 3. 本地回环与局域网私网地址（如本机/局域网 Ollama、vLLM）始终走独立直连 Transport，不误走外网代理
	for _, localURL := range []string{
		"http://127.0.0.1:11434/v1/chat/completions",
		"http://192.168.200.123:8254/v1/chat/completions",
		"http://10.0.0.8:8000/v1/models",
		"http://172.16.1.5:11434/v1/models",
		"http://100.64.1.2:8080/v1/models",
		"http://nas.local:11434/v1/models",
		"http://ollama:11434/v1/models",
	} {
		localClient := newHTTPClient(localURL, 5*time.Second)
		if localClient.Transport == c3.Transport {
			t.Fatalf("本地/局域网 AI 请求 %s 不应复用远端代理 Transport", localURL)
		}
		localTr := localClient.Transport.(*http.Transport)
		if localTr.Proxy != nil {
			t.Fatalf("本地/局域网 AI Transport (%s) 必须强制直连", localURL)
		}
	}

	// 4. 公网自建 HTTP/HTTPS 接口仍走远端代理 Transport
	for _, pubURL := range []string{
		"http://relay.example.com:8080/v1/chat/completions",
		"http://localhost.attacker.com/v1/models",
		"http://192.168.1.1.evil.com/v1/models",
	} {
		pubClient := newHTTPClient(pubURL, 5*time.Second)
		if pubClient.Transport != c3.Transport {
			t.Fatalf("公网 AI 请求 %s 应走远端代理 Transport", pubURL)
		}
	}
}

func TestValidateBaseURLAllowsHTTPAndPrivateLAN(t *testing.T) {
	// 允许局域网与自建 HTTP/HTTPS AI 接口
	for _, valid := range []string{
		"http://192.168.200.123:8254/v1",
		"http://127.0.0.1:11434/v1",
		"http://10.0.0.5:8000/v1",
		"http://nas.local:11434/v1",
		"http://relay.example.com:8080/v1",
		"https://api.openai.com/v1",
	} {
		if _, _, err := validateBaseURL(valid); err != nil {
			t.Fatalf("合法 AI 接口 %s 不应被拒绝: %v", valid, err)
		}
	}

	// 依然拒绝非法协议与残缺 URL
	for _, invalid := range []string{
		"ftp://192.168.1.2/v1",
		"file:///etc/passwd",
		"not-a-url",
		"http://",
	} {
		if _, _, err := validateBaseURL(invalid); err == nil {
			t.Fatalf("非法 AI 接口 %s 必须被拒绝", invalid)
		}
	}

	// 局域网部署的自定义模型允许留空 API Key
	ep, model, key, err := resolveAndValidate(Config{
		Provider: "custom",
		BaseURL:  "http://192.168.200.123:8254/v1",
		Model:    "qwen2.5:14b",
	}, "")
	if err != nil {
		t.Fatalf("局域网自定义模型留空 API Key 应允许通过: %v", err)
	}
	if ep != "http://192.168.200.123:8254/v1/chat/completions" || model != "qwen2.5:14b" || key != "" {
		t.Fatalf("unexpected resolved values: ep=%q model=%q key=%q", ep, model, key)
	}

	// 公网自定义接口未填 API Key 仍需提示填写
	if _, _, _, err := resolveAndValidate(Config{
		Provider: "custom",
		BaseURL:  "http://relay.example.com:8080/v1",
		Model:    "gpt-4o-mini",
	}, ""); err == nil {
		t.Fatal("公网自定义接口留空 API Key 应返回提示错误")
	}

	// 即使放开主动配置 http://，仍严格禁止从 https:// 降级重定向至明文 http://
	c := newHTTPClient("https://api.openai.com/v1/models", 5*time.Second)
	prevReq, _ := http.NewRequest(http.MethodGet, "https://api.openai.com/v1/models", nil)
	nextReq, _ := http.NewRequest(http.MethodGet, "http://api.openai.com/v1/models", nil)
	if err := c.CheckRedirect(nextReq, []*http.Request{prevReq}); err == nil {
		t.Fatal("必须继续拒绝从 HTTPS 降级重定向至明文 HTTP")
	}
}
