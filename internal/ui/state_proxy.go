package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/store"
)

// proxyProbeFn 代理连通性探测函数，单测中可替换以验证状态流转。
var proxyProbeFn = netcfg.TestProxy

// proxySettingsState 集中管理设置面板中的软件内独立代理状态与异步探测生命周期。
type proxySettingsState struct {
	mode               *myui.Signal[string] // "system" | "custom" | "direct"
	scheme             *myui.Signal[string] // "http" | "socks5"
	address            *myui.Signal[string] // 展示给用户的地址输入（如 "127.0.0.1:7890"）
	username           *myui.Signal[string] // 可选用户名
	password           *myui.Signal[string] // 表单新输入的密码（保存后立即清空）
	passwordConfigured *myui.Signal[bool]   // vault.enc 中是否已保存密码
	showPassword       *myui.Signal[bool]   // 是否明文显示密码输入框
	bypassDomestic     *myui.Signal[bool]   // 国内常见邮箱直连优先
	testing            *myui.Signal[bool]
	testState          *myui.Signal[ActionBtnState]
	saveState          *myui.Signal[ActionBtnState]
	testMsg            *myui.Signal[string]
	testErr            *myui.Signal[string]

	opMu          sync.Mutex
	savedPassword string // 仅放内存（来自 vault.enc 或本次会话保存）
	testSeq       uint64
	testCancel    context.CancelFunc
}

func (m *MailModel) initProxyState(prefs store.Prefs) {
	mode := netcfg.NormalizeMode(prefs.ProxyMode)
	uiScheme, hostPort := netcfg.ParseSchemeAndHost(prefs.ProxyAddress)
	bypass := prefs.EffectiveProxyBypassDomestic()

	var savedPwd string
	if m.engine != nil && !m.isDemoMode.Peek() {
		savedPwd = m.engine.Store().LoadProxyPassword()
	}

	m.proxy = &proxySettingsState{
		mode:               myui.NewSignal(mode),
		scheme:             myui.NewSignal(uiScheme),
		address:            myui.NewSignal(hostPort),
		username:           myui.NewSignal(strings.TrimSpace(prefs.ProxyUsername)),
		password:           myui.NewSignal(""),
		passwordConfigured: myui.NewSignal(savedPwd != ""),
		showPassword:       myui.NewSignal(false),
		bypassDomestic:     myui.NewSignal(bypass),
		testing:            myui.NewSignal(false),
		testState:          myui.NewSignal(ActionIdle),
		saveState:          myui.NewSignal(ActionIdle),
		testMsg:            myui.NewSignal(""),
		testErr:            myui.NewSignal(""),
		savedPassword:      savedPwd,
	}

	// 启动加载真实 Store 时立即将持久化的代理配置同步到全局运行时网络层
	if m.engine != nil {
		cfg := m.buildProxyConfigFromState(false)
		if cfg.Mode != netcfg.ModeCustom || cfg.Validate() == nil {
			netcfg.Set(cfg)
		} else {
			netcfg.Set(netcfg.DefaultConfig())
		}
	}
}

func (m *MailModel) ensureProxyState() *proxySettingsState {
	if m.proxy == nil {
		m.initProxyState(store.Prefs{
			ProxyMode:           netcfg.ModeSystem,
			ProxyBypassDomestic: store.BoolPtr(true),
		})
	}
	return m.proxy
}

// buildProxyConfigFromState 按当前 UI 表单构造代理配置。
// includeInputPassword 为 true 时优先使用密码框未保存的新输入，否则回退已加密保存密码。
func (m *MailModel) buildProxyConfigFromState(includeInputPassword bool) netcfg.ProxyConfig {
	ps := m.ensureProxyState()
	mode := netcfg.NormalizeMode(ps.mode.Peek())
	addr := netcfg.BuildAddress(ps.scheme.Peek(), ps.address.Peek())
	user := strings.TrimSpace(ps.username.Peek())

	ps.opMu.Lock()
	pwd := ps.savedPassword
	ps.opMu.Unlock()
	if includeInputPassword {
		if typed := ps.password.Peek(); typed != "" {
			pwd = typed
		}
	}

	return netcfg.ProxyConfig{
		Mode:           mode,
		Address:        addr,
		Username:       user,
		Password:       pwd,
		BypassDomestic: ps.bypassDomestic.Peek(),
	}
}

// proxyPrefsFields 返回写入 prefs.json 的安全代理字段（绝不含明文密码）。
func (m *MailModel) proxyPrefsFields() (mode, address, username string, bypassDomestic *bool) {
	ps := m.ensureProxyState()
	mode = netcfg.NormalizeMode(ps.mode.Peek())
	rawAddr := netcfg.BuildAddress(ps.scheme.Peek(), ps.address.Peek())
	address = netcfg.StripAddressCredentials(rawAddr)
	username = strings.TrimSpace(ps.username.Peek())
	bypassDomestic = store.BoolPtr(ps.bypassDomestic.Peek())
	return
}

// SetProxyMode 切换网络代理模式（跟随系统 / 自定义代理 / 强制直连）。
func (m *MailModel) SetProxyMode(mode string) {
	ps := m.ensureProxyState()
	norm := netcfg.NormalizeMode(mode)
	m.cancelPendingProxyTest()
	ps.testMsg.Set("")
	ps.testErr.Set("")
	ps.testState.Set(ActionIdle)
	ps.mode.Set(norm)

	switch norm {
	case netcfg.ModeSystem:
		netcfg.Set(m.buildProxyConfigFromState(false))
		m.SavePrefs()
		m.Notify("网络代理已切换为跟随系统")
	case netcfg.ModeDirect:
		netcfg.Set(m.buildProxyConfigFromState(false))
		m.SavePrefs()
		m.Notify("网络代理已切换为强制直连")
	case netcfg.ModeCustom:
		// 若已有合法自定义代理地址，立即切换生效并持久化；若为空则等待用户填写后点击保存
		cfg := m.buildProxyConfigFromState(false)
		if cfg.Validate() == nil {
			netcfg.Set(cfg)
			m.SavePrefs()
		}
	}
}

// SetProxyScheme 切换自定义代理协议（HTTP / SOCKS5）。
func (m *MailModel) SetProxyScheme(scheme string) {
	ps := m.ensureProxyState()
	uiScheme := netcfg.SchemeHTTP
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(scheme)), "socks5") {
		uiScheme = netcfg.SchemeSOCKS5
	}
	// 若输入框内此前带有完整协议前缀，切换协议时自动清理旧前缀以免混淆
	raw := strings.TrimSpace(ps.address.Peek())
	if strings.Contains(raw, "://") {
		_, hostPort := netcfg.ParseSchemeAndHost(raw)
		if strings.HasPrefix(hostPort, "https://") && uiScheme == netcfg.SchemeSOCKS5 {
			hostPort = strings.TrimPrefix(hostPort, "https://")
		}
		ps.address.Set(hostPort)
	}
	ps.scheme.Set(uiScheme)
	ps.testErr.Set("")
}

// SetProxyBypassDomestic 切换“国内邮箱直连优先”开关。
func (m *MailModel) SetProxyBypassDomestic(v bool) {
	ps := m.ensureProxyState()
	ps.bypassDomestic.Set(v)
	cfg := m.buildProxyConfigFromState(false)
	if cfg.Mode != netcfg.ModeCustom || cfg.Validate() == nil {
		netcfg.Set(cfg)
		m.SavePrefs()
	}
}

// ToggleProxyShowPassword 切换代理密码明文/掩码显示状态。
func (m *MailModel) ToggleProxyShowPassword() {
	ps := m.ensureProxyState()
	ps.showPassword.Set(!ps.showPassword.Peek())
}

// ClearProxyPassword 清除已保存的代理密码（含加密保险箱 vault.enc 与内存缓存）。
func (m *MailModel) ClearProxyPassword() {
	ps := m.ensureProxyState()
	ps.opMu.Lock()
	ps.savedPassword = ""
	ps.opMu.Unlock()
	ps.password.Set("")
	ps.passwordConfigured.Set(false)
	ps.showPassword.Set(false)
	ps.testErr.Set("")

	if m.engine != nil && !m.isDemoMode.Peek() {
		if err := m.engine.Store().ClearProxyPassword(); err != nil {
			ps.testErr.Set("清除代理密码失败：" + err.Error())
			return
		}
	}
	cfg := m.buildProxyConfigFromState(false)
	if cfg.Mode != netcfg.ModeCustom || cfg.Validate() == nil {
		netcfg.Set(cfg)
	}
	m.flashTransientMessage(ps.testMsg, "已清除已保存的代理密码", 2600*time.Millisecond)
	m.Notify("已清除代理密码")
}

// SaveProxyConfig 校验并保存当前网络代理设置（密码加密写入 vault.enc，prefs.json 不留明文），并立即全链路生效。
func (m *MailModel) SaveProxyConfig() {
	ps := m.ensureProxyState()
	ps.testMsg.Set("")
	ps.testErr.Set("")

	typedPwd := ps.password.Peek()
	cfg := m.buildProxyConfigFromState(true)
	if err := cfg.Validate(); err != nil {
		ps.testErr.Set(err.Error())
		m.flashActionState(ps.saveState, ActionError, 2200*time.Millisecond)
		return
	}

	norm := cfg.Normalize()
	// 判断是否需要写入新密码（含用户主动输入或从粘贴 URL 中自动提取的密码）
	ps.opMu.Lock()
	prevSavedPwd := ps.savedPassword
	ps.opMu.Unlock()
	needSaveNewPwd := typedPwd != "" || (norm.Password != "" && norm.Password != prevSavedPwd)

	if needSaveNewPwd {
		if m.engine != nil && !m.isDemoMode.Peek() {
			if err := m.engine.Store().SaveProxyPassword(norm.Password); err != nil {
				ps.testErr.Set("加密保存代理密码失败：" + err.Error())
				m.flashActionState(ps.saveState, ActionError, 2200*time.Millisecond)
				return
			}
		}
		ps.opMu.Lock()
		ps.savedPassword = norm.Password
		ps.opMu.Unlock()
		ps.passwordConfigured.Set(true)
		ps.password.Set("")
		ps.showPassword.Set(false)
	}

	// 将规范化后的地址与用户名回填至表单（自动剥离粘贴 URL 中可能内嵌的明文密码）
	uiScheme, hostPort := netcfg.ParseSchemeAndHost(norm.Address)
	ps.scheme.Set(uiScheme)
	ps.address.Set(hostPort)
	ps.username.Set(norm.Username)

	netcfg.Set(norm)
	m.SavePrefs()
	m.flashTransientMessage(ps.testMsg, "已保存代理配置并立即生效", 3200*time.Millisecond)
	m.flashActionState(ps.saveState, ActionSuccess, 1800*time.Millisecond)
	m.Notify("已保存网络代理配置")
}

// TestProxyConnection 异步探测当前表单代理配置的连通性与延迟，采用代际号防止并发串扰。
func (m *MailModel) TestProxyConnection() {
	ps := m.ensureProxyState()
	cfg := m.buildProxyConfigFromState(true)
	if err := cfg.Validate(); err != nil {
		ps.testErr.Set(err.Error())
		ps.testMsg.Set("")
		m.flashActionState(ps.testState, ActionError, 2200*time.Millisecond)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	ps.opMu.Lock()
	if ps.testCancel != nil {
		ps.testCancel()
	}
	ps.testSeq++
	seq := ps.testSeq
	ps.testCancel = cancel
	ps.opMu.Unlock()

	ps.testing.Set(true)
	ps.testState.Set(ActionPending)
	ps.testMsg.Set("")
	ps.testErr.Set("")

	go func() {
		defer cancel()
		res, err := proxyProbeFn(ctx, cfg, "")
		m.dispatch(func() {
			ps.opMu.Lock()
			stale := ps.testSeq != seq
			if !stale {
				ps.testCancel = nil
			}
			ps.opMu.Unlock()
			if stale {
				return
			}
			ps.testing.Set(false)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					ps.testState.Set(ActionIdle)
					return
				}
				ps.testErr.Set(err.Error())
				m.flashActionState(ps.testState, ActionError, 2400*time.Millisecond)
				return
			}
			msg := strings.TrimSpace(res.Summary)
			if msg == "" {
				msg = "代理连接成功"
			}
			ps.testMsg.Set(msg)
			m.flashActionState(ps.testState, ActionSuccess, 2200*time.Millisecond)
		})
	}()
}

// cancelPendingProxyTest 取消在途的代理连通性测试，避免关闭设置窗口后残留回调。
func (m *MailModel) cancelPendingProxyTest() {
	if m.proxy == nil {
		return
	}
	ps := m.proxy
	ps.opMu.Lock()
	cancel := ps.testCancel
	ps.testCancel = nil
	ps.testSeq++
	ps.opMu.Unlock()
	if cancel != nil {
		cancel()
	}
	ps.testing.Set(false)
	if ps.testState.Peek() == ActionPending {
		ps.testState.Set(ActionIdle)
	}
}
