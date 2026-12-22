package ui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/store"
)

func TestProxySettingsUIInteractionsAndZeroViolations(t *testing.T) {
	t.Cleanup(func() {
		netcfg.Set(netcfg.DefaultConfig())
		proxyProbeFn = netcfg.TestProxy
	})

	// 注入可控探测函数：用 gate 精确同步，避免无头 Tester(m.win==nil) 中后台回调与 tt.Click/tt.Advance 竞态
	var (
		probeErr     error
		probeGate    = make(chan struct{})
		probeStarted = make(chan struct{}, 4)
	)
	proxyProbeFn = func(ctx context.Context, cfg netcfg.ProxyConfig, targetAddr string) (netcfg.TestResult, error) {
		probeStarted <- struct{}{}
		<-probeGate
		if probeErr != nil {
			return netcfg.TestResult{}, probeErr
		}
		return netcfg.TestResult{
			OK:      true,
			Latency: 28 * time.Millisecond,
			Via:     cfg.RedactedAddress(),
			Summary: "代理连接成功 · 28 ms（" + cfg.RedactedAddress() + " → imap.gmail.com:993）",
		}, nil
	}

	tmp := t.TempDir()
	st, err := store.New(tmp)
	if err != nil {
		t.Fatalf("创建临时 Store 失败: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("创建 Engine 失败: %v", err)
	}

	m := NewMailModel(eng, false)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(300 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 打开设置 → 通用与外观，切到「自定义」代理模式
	m.OpenSettingsTab("general")
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("自定义"); err != nil {
		t.Fatalf("点击「自定义」代理模式失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if m.proxy.mode.Peek() != netcfg.ModeCustom {
		t.Fatalf("代理模式应切换为 custom，实际=%q", m.proxy.mode.Peek())
	}

	// 2. 切换协议为 SOCKS5，输入服务器地址、用户名与密码并切换密码可见性
	tt.Scroll(myui.Point{X: 820, Y: 520}, 0, 420)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("SOCKS5"); err != nil {
		t.Fatalf("点击「SOCKS5」协议失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	m.proxy.address.Set("127.0.0.1:7891")
	m.proxy.username.Set("plume-user")
	m.proxy.password.Set("UltraSecretProxyPwd!")
	m.ToggleProxyShowPassword()
	tt.Advance(200 * time.Millisecond)
	m.ToggleProxyShowPassword()
	tt.Advance(150 * time.Millisecond)

	// 3. 保存配置：验证即时生效、vault.enc 加密存储、prefs.json 绝不含明文密码
	tt.Scroll(myui.Point{X: 820, Y: 520}, 0, 420)
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("保存配置"); err != nil {
		t.Fatalf("点击「保存配置」失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if m.proxy.password.Peek() != "" || !m.proxy.passwordConfigured.Peek() {
		t.Fatal("保存后密码输入框应清空且 passwordConfigured 应为 true")
	}

	activeCfg := netcfg.Get()
	if activeCfg.Mode != netcfg.ModeCustom || activeCfg.Address != "socks5://127.0.0.1:7891" ||
		activeCfg.Username != "plume-user" || activeCfg.Password != "UltraSecretProxyPwd!" || !activeCfg.BypassDomestic {
		t.Fatalf("运行时代理配置未即时生效: %+v", activeCfg)
	}

	rawPrefs, err := os.ReadFile(filepath.Join(tmp, "prefs.json"))
	if err != nil {
		t.Fatalf("读取 prefs.json 失败: %v", err)
	}
	if strings.Contains(string(rawPrefs), "UltraSecretProxyPwd!") {
		t.Fatalf("prefs.json 不得包含明文代理密码: %s", string(rawPrefs))
	}
	if gotPwd := st.LoadProxyPassword(); gotPwd != "UltraSecretProxyPwd!" {
		t.Fatalf("保险箱未保存代理密码: got=%q", gotPwd)
	}

	// 4. 点击「测试代理连接」验证 Pending -> Success 完整状态流转
	if err := tt.Click("测试代理连接"); err != nil {
		t.Fatalf("点击「测试代理连接」失败: %v", err)
	}
	<-probeStarted
	tt.Advance(100 * time.Millisecond)
	if m.proxy.testState.Peek() != ActionPending {
		t.Fatalf("探测中按钮状态应为 ActionPending，实际=%v", m.proxy.testState.Peek())
	}
	probeGate <- struct{}{}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !m.proxy.testing.Peek() && m.proxy.testState.Peek() == ActionSuccess {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tt.Advance(200 * time.Millisecond)
	if !strings.Contains(m.proxy.testMsg.Peek(), "代理连接成功") {
		t.Fatalf("预期展示测试成功提示，实际 msg=%q err=%q", m.proxy.testMsg.Peek(), m.proxy.testErr.Peek())
	}

	// 5. 模拟探测失败，验证 Pending -> Error 状态流转
	probeErr = errors.New("SOCKS5 认证失败，请检查用户名与密码")
	m.TestProxyConnection()
	<-probeStarted
	probeGate <- struct{}{}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !m.proxy.testing.Peek() && m.proxy.testState.Peek() == ActionError {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tt.Advance(200 * time.Millisecond)
	if !strings.Contains(m.proxy.testErr.Peek(), "认证失败") {
		t.Fatalf("预期展示认证失败提示，实际 err=%q", m.proxy.testErr.Peek())
	}

	// 6. 关闭「国内邮箱直连优先」开关
	m.SetProxyBypassDomestic(false)
	tt.Advance(150 * time.Millisecond)
	if netcfg.Get().BypassDomestic {
		t.Fatal("关闭国内邮箱直连优先后运行时配置应立即变为 false")
	}

	// 7. 切到 Smartisan 风格与深色模式，验证双风格双主题下零信号违规
	m.SetUIStyle(store.UIStyleSmartisan)
	tt.Advance(200 * time.Millisecond)
	m.ToggleDarkMode()
	tt.SetDark(true)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 8. 模拟应用重启：新建 Model 应自动加载持久化代理与 vault.enc 密码并同步到 netcfg
	netcfg.Set(netcfg.DefaultConfig())
	restarted := NewMailModel(eng, false)
	if restarted.proxy.mode.Peek() != netcfg.ModeCustom || restarted.proxy.scheme.Peek() != netcfg.SchemeSOCKS5 ||
		restarted.proxy.address.Peek() != "127.0.0.1:7891" || !restarted.proxy.passwordConfigured.Peek() {
		t.Fatalf("重启后表单代理状态未正确还原: mode=%q scheme=%q addr=%q hasPwd=%v",
			restarted.proxy.mode.Peek(), restarted.proxy.scheme.Peek(), restarted.proxy.address.Peek(), restarted.proxy.passwordConfigured.Peek())
	}
	if got := netcfg.Get(); got.Mode != netcfg.ModeCustom || got.Password != "UltraSecretProxyPwd!" || got.BypassDomestic {
		t.Fatalf("重启后运行时 netcfg 未正确初始化: %+v", got)
	}

	// 9. 清除已保存密码并切换到「强制直连」模式
	m.ClearProxyPassword()
	tt.Advance(150 * time.Millisecond)
	if st.LoadProxyPassword() != "" {
		t.Fatal("清除代理密码后保险箱应为空")
	}
	// 切换界面风格后设置页重新挂载，滚动到网络代理区域。
	tt.Scroll(myui.Point{X: 820, Y: 520}, 0, 420)
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("强制直连"); err != nil {
		t.Fatalf("点击「强制直连」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if netcfg.Get().Mode != netcfg.ModeDirect {
		t.Fatalf("切换强制直连后运行时应立即变为 direct，实际=%q", netcfg.Get().Mode)
	}

	m.CloseSettings()
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

func TestBuildUpdateRoutesFollowsProxyModes(t *testing.T) {
	t.Cleanup(func() { netcfg.Set(netcfg.DefaultConfig()) })
	target := "https://github.com/KevinXC5/plume/releases/latest/download/update-darwin-arm64.json"

	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	routes := buildUpdateRoutes(target, 5*time.Second)
	if len(routes) != 1 || routes[0].name != "direct" || routes[0].transport.Proxy != nil {
		t.Fatalf("direct 模式更新路由异常: %+v", routes)
	}

	netcfg.Set(netcfg.ProxyConfig{
		Mode:    netcfg.ModeCustom,
		Address: "http://127.0.0.1:7890",
	})
	routes = buildUpdateRoutes(target, 5*time.Second)
	if len(routes) != 1 || routes[0].name != "custom-proxy" || routes[0].transport.Proxy == nil {
		t.Fatalf("custom 模式更新路由异常: %+v", routes)
	}
	req, _ := http.NewRequest(http.MethodGet, target, nil)
	pu, err := routes[0].transport.Proxy(req)
	if err != nil || pu == nil || pu.Host != "127.0.0.1:7890" {
		t.Fatalf("custom 模式更新代理地址异常: u=%v err=%v", pu, err)
	}

	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeSystem})
	routes = buildUpdateRoutes(target, 5*time.Second)
	if len(routes) != 2 || routes[0].name != "system-proxy" || routes[1].name != "direct" {
		t.Fatalf("system 模式更新路由异常: %+v", routes)
	}
}
