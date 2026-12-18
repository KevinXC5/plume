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

func TestAIProviderConfigPreservedAcrossSwitchAndRestart(t *testing.T) {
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
	// 1. DeepSeek 选中 deepseek-flash 并保存（模拟拉取到模型后单选并保存）
	m.aiAPIKeyInput.Set("sk-deepseek-flash-key")
	m.aiAvailableModels.Set([]string{"deepseek-flash", "deepseek-v4-pro"})
	m.cacheAIModels("deepseek", "https://api.deepseek.com/v1", []string{"deepseek-flash", "deepseek-v4-pro"})
	m.aiModel.Set("deepseek-flash")
	m.SaveAIConfig()

	// 2. 重复点击当前供应商（deepseek）不应把模型重置回 deepseek-chat，也不应清空已拉取列表
	m.SelectAIProvider("deepseek")
	if got := m.aiModel.Peek(); got != "deepseek-flash" {
		t.Fatalf("重复点击当前供应商不应重置模型: got=%q want=%q", got, "deepseek-flash")
	}
	if got := m.aiAvailableModels.Peek(); len(got) != 2 {
		t.Fatalf("重复点击当前供应商不应清空已拉取模型列表: got=%+v", got)
	}

	// 3. 切到 OpenAI（未点击保存），即使触发其他 SavePrefs 也不应覆盖已保存的 DeepSeek 生效配置
	m.SelectAIProvider("openai")
	if got := m.aiModel.Peek(); got != "gpt-4o-mini" {
		t.Fatalf("未保存过的 OpenAI 应回退默认模型: got=%q", got)
	}
	if len(m.aiAvailableModels.Peek()) != 0 {
		t.Fatalf("切到未拉取模型的 OpenAI 不应混入 DeepSeek 模型列表: %+v", m.aiAvailableModels.Peek())
	}
	m.SavePrefs()
	if p := st.LoadPrefs(); p.AIProvider != "deepseek" || p.AIModel != "deepseek-flash" {
		t.Fatalf("未保存的供应商切换草稿不应覆盖持久化生效配置: provider=%q model=%q", p.AIProvider, p.AIModel)
	}

	// 4. 切回 DeepSeek 必须恢复已保存的 deepseek-flash、专属密钥与已拉取模型列表
	m.SelectAIProvider("deepseek")
	if got := m.aiModel.Peek(); got != "deepseek-flash" {
		t.Fatalf("切回 DeepSeek 应恢复已保存模型 deepseek-flash，实际 got=%q", got)
	}
	if !m.aiKeyConfigured.Peek() || m.resolvedAIKey() != "sk-deepseek-flash-key" {
		t.Fatal("切回 DeepSeek 应恢复专属密钥状态")
	}
	if got := m.aiAvailableModels.Peek(); len(got) != 2 || got[0] != "deepseek-flash" {
		t.Fatalf("切回 DeepSeek 应恢复已缓存模型列表: got=%+v", got)
	}

	// 5. 切到未保存过的 custom 不应残留上一个供应商的非预设模型名；保存 custom 后再切走切回两边各自独立保留
	m.SelectAIProvider("custom")
	if m.aiBaseURL.Peek() != "" || m.aiModel.Peek() != "" {
		t.Fatalf("未保存过的 custom 不应残留旧供应商地址或模型: url=%q model=%q", m.aiBaseURL.Peek(), m.aiModel.Peek())
	}
	m.aiBaseURL.Set("https://relay.example.com/v1")
	m.aiModel.Set("my-custom-model")
	m.aiAPIKeyInput.Set("sk-custom-key")
	m.SaveAIConfig()

	m.SelectAIProvider("deepseek")
	if got := m.aiModel.Peek(); got != "deepseek-flash" {
		t.Fatalf("保存 custom 后再切回 DeepSeek 仍应保留 deepseek-flash，实际 got=%q", got)
	}
	m.SelectAIProvider("custom")
	if m.aiBaseURL.Peek() != "https://relay.example.com/v1" || m.aiModel.Peek() != "my-custom-model" {
		t.Fatalf("切回 custom 应恢复已保存地址与模型: url=%q model=%q", m.aiBaseURL.Peek(), m.aiModel.Peek())
	}

	// 6. 模拟重启：重建 MailModel 后，当前生效为 custom，再切回 DeepSeek 依然精准恢复 deepseek-flash
	m2 := NewMailModel(eng, false)
	if m2.aiProvider.Peek() != "custom" || m2.aiModel.Peek() != "my-custom-model" {
		t.Fatalf("重启后应恢复最后保存的生效配置: provider=%q model=%q", m2.aiProvider.Peek(), m2.aiModel.Peek())
	}
	m2.SelectAIProvider("deepseek")
	if got := m2.aiModel.Peek(); got != "deepseek-flash" {
		t.Fatalf("重启后切回 DeepSeek 仍应恢复 deepseek-flash，实际 got=%q", got)
	}
}
