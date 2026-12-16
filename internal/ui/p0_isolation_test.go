package ui

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/KevinXC5/plume/internal/ai"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestAIKeyIsolationAcrossProvidersAndLocalURLCheck(t *testing.T) {
	if isLocalAIBaseURL("http://localhost.attacker.com/v1") || isLocalAIBaseURL("http://192.168.1.1.evil.com/v1") {
		t.Fatal("isLocalAIBaseURL 不得将公网伪装域名误判为本地/局域网地址")
	}
	for _, localURL := range []string{
		"http://127.0.0.1:11434/v1",
		"http://[::1]:11434/v1",
		"http://192.168.200.123:8254/v1",
		"http://10.0.0.8:8000/v1",
		"http://172.16.0.9:11434/v1",
		"http://100.64.1.2:8080/v1",
		"http://nas.local:11434/v1",
	} {
		if !isLocalAIBaseURL(localURL) {
			t.Fatalf("合法本机/局域网地址 %s 应被识别为本地 AI 接口", localURL)
		}
	}

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	m := NewMailModel(eng, false)
	m.SelectAIProvider("deepseek")
	m.aiAPIKeyInput.Set("sk-deepseek-secret-key")
	m.SaveAIConfig()

	if !m.aiKeyConfigured.Peek() || m.resolvedAIKey() != "sk-deepseek-secret-key" {
		t.Fatalf("DeepSeek 密钥应已按来源保存并可读取")
	}

	// 切换到 OpenAI 后，绝不能复用 DeepSeek 的密钥
	m.SelectAIProvider("openai")
	if m.aiKeyConfigured.Peek() {
		t.Fatal("切换到未配置密钥的新供应商后，aiKeyConfigured 必须为 false")
	}
	if got := m.resolvedAIKey(); got != "" {
		t.Fatalf("切换到 OpenAI 后不得复用旧供应商密钥，实际 got=%q", got)
	}

	// 切回 DeepSeek 仍可读取其专属密钥
	m.SelectAIProvider("deepseek")
	if !m.aiKeyConfigured.Peek() || m.resolvedAIKey() != "sk-deepseek-secret-key" {
		t.Fatalf("切回原供应商应恢复其专属密钥")
	}
}

func TestDemoModeLockedAgainstRealEngineReload(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	realAcct := mail.AccountConfig{
		ID:       "acct-real-private",
		Provider: mail.ProviderIMAP,
		Email:    "private@corp.example",
		Label:    "真实私人邮箱",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{realAcct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	m := NewMailModel(eng, true)
	if !m.isDemoMode.Peek() {
		t.Fatal("forceDemo=true 时必须处于演示模式")
	}
	// 即使后台触发 reloadFromEngine，演示模式也必须锁死不混入真实账号
	m.reloadFromEngine()
	if !m.isDemoMode.Peek() {
		t.Fatal("演示模式下调用 reloadFromEngine 不得退出演示模式")
	}
	for _, a := range m.accounts.Peek() {
		if a.Email == "private@corp.example" {
			t.Fatal("演示模式泄露了真实账号数据")
		}
	}
}

func TestCheckUpdateRedirectBlocksHTTPSDowngrade(t *testing.T) {
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://github.com/KevinXC5/plume/releases/latest/download/update.json", nil)
	httpTarget, _ := http.NewRequest(http.MethodGet, "http://evil.example/update.json", nil)
	if err := checkUpdateRedirect(httpTarget, []*http.Request{httpsReq}); err == nil {
		t.Fatal("必须拒绝从 HTTPS 降级重定向至明文 HTTP")
	}

	httpsTarget, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/release.tar.gz", nil)
	if err := checkUpdateRedirect(httpsTarget, []*http.Request{httpsReq}); err != nil {
		t.Fatalf("合法 HTTPS 重定向不应被拒绝: %v", err)
	}

	// 顺带验证非法协议 AI BaseURL 仍被拒绝
	if _, err := ai.ListModels(t.Context(), ai.Config{BaseURL: "file:///etc/passwd"}, "k"); err == nil {
		t.Fatal("AI 接口必须拒绝非 http(s) 协议")
	}
	u, _ := url.Parse("https://api.openai.com/v1")
	if u.Scheme != "https" {
		t.Fatal("unexpected scheme")
	}
}
