package ui

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/KevinXC5/plume/internal/cliinstall"
	"github.com/KevinXC5/plume/internal/control"
	"github.com/KevinXC5/plume/internal/store"
)

// cliRuntimeHooks 允许单元测试注入隔离的软链安装/卸载实现，避免触碰宿主机 PATH。
type cliRuntimeHooks struct {
	exePath   func() string
	install   func(cliinstall.Options) (cliinstall.Status, error)
	uninstall func(cliinstall.Options) (cliinstall.Status, error)
	detect    func(cliinstall.Options) cliinstall.Status
}

func defaultCLIStatusText(mode string) string {
	switch store.NormalizeCLIAccessMode(mode) {
	case store.CLIAccessReadOnly:
		return "仅读取与同步模式待启动"
	case store.CLIAccessOrganize:
		return "允许整理与建规则模式待启动"
	default:
		return "已关闭：未监听本地端口，未创建 plume 命令行软链"
	}
}

func (m *MailModel) resolveCLIHooks() cliRuntimeHooks {
	if m.cliHooks != nil {
		return *m.cliHooks
	}
	return cliRuntimeHooks{
		exePath: func() string {
			exe, err := os.Executable()
			if err != nil {
				return ""
			}
			if eval, err := filepath.EvalSymlinks(exe); err == nil && strings.TrimSpace(eval) != "" {
				return eval
			}
			return exe
		},
		install:   cliinstall.Install,
		uninstall: cliinstall.Uninstall,
		detect:    cliinstall.Detect,
	}
}

// StartCLIIfEnabled 在桌面应用就绪后按用户持久化配置启动本地 CLI 控制服务；
// 若配置为默认关闭（off），绝不监听端口也不创建任何软链。
func (m *MailModel) StartCLIIfEnabled() {
	if m == nil {
		return
	}
	mode := store.NormalizeCLIAccessMode(m.cliAccessMode.Peek())
	if mode == store.CLIAccessOff {
		m.dispatch(func() {
			m.cliListenAddr.Set("")
			m.cliStatusErr.Set("")
			m.cliStatusText.Set(defaultCLIStatusText(store.CLIAccessOff))
		})
		return
	}
	m.applyCLIAccessMode(mode, false)
}

// SetCLIAccessMode 在设置页切换本地 CLI 权限档位：
// - 开启（readonly / organize）时立即启动/热更新本地控制服务并按需创建 plume 软链；
// - 关闭（off）时立即停服、删除 plume.run.json 并安全移除由 Plume 创建的命令行软链。
func (m *MailModel) SetCLIAccessMode(mode string) {
	if m == nil {
		return
	}
	m.applyCLIAccessMode(store.NormalizeCLIAccessMode(mode), true)
}

func (m *MailModel) applyCLIAccessMode(mode string, savePrefs bool) {
	hooks := m.resolveCLIHooks()
	exe := strings.TrimSpace(hooks.exePath())

	m.cliMu.Lock()
	defer m.cliMu.Unlock()

	if mode == store.CLIAccessOff {
		if m.cliSrv != nil {
			_ = m.cliSrv.Close()
			m.cliSrv = nil
		}
		recorded := strings.TrimSpace(m.cliLinkPath.Peek())
		var uninstallErr string
		unSt, err := hooks.uninstall(cliinstall.Options{
			ExecutablePath:   exe,
			RecordedLinkPath: recorded,
		})
		if err != nil {
			uninstallErr = err.Error()
			log.Printf("[cli] 关闭时移除软链失败: %v", err)
		}
		statusMsg := "已关闭：本地控制服务已停止，未建立命令行软链"
		if unSt.Removed {
			statusMsg = "已关闭：本地控制服务已停止，" + unSt.Detail
		}
		m.dispatch(func() {
			m.cliAccessMode.Set(store.CLIAccessOff)
			m.cliListenAddr.Set("")
			if err == nil {
				m.cliLinkPath.Set("")
			}
			m.cliStatusErr.Set(uninstallErr)
			m.cliStatusText.Set(statusMsg)
			if savePrefs {
				m.SavePrefs()
			}
		})
		return
	}

	if m.engine == nil {
		m.dispatch(func() {
			m.cliAccessMode.Set(store.CLIAccessOff)
			m.cliStatusErr.Set("当前处于演示或未初始化状态，无法开启本地 CLI 控制服务")
		})
		return
	}

	// 启动或热切换本地控制服务
	if m.cliSrv == nil {
		srv, err := control.StartServer(m.engine, control.ServerOptions{
			Mode: mode,
			OnDataChanged: func() {
				m.reloadFromEngine()
			},
		})
		if err != nil {
			log.Printf("[cli] 启动本地控制服务失败: %v", err)
			m.dispatch(func() {
				m.cliAccessMode.Set(store.CLIAccessOff)
				m.cliListenAddr.Set("")
				m.cliStatusErr.Set("启动本地控制服务失败：" + err.Error())
				if savePrefs {
					m.SavePrefs()
				}
			})
			return
		}
		m.cliSrv = srv
	} else if err := m.cliSrv.SetMode(mode); err != nil {
		log.Printf("[cli] 切换本地控制权限失败: %v", err)
		m.dispatch(func() {
			m.cliStatusErr.Set("切换权限失败：" + err.Error())
		})
		return
	}

	addr := m.cliSrv.Addr()
	linkPath := strings.TrimSpace(m.cliLinkPath.Peek())
	var linkErr string
	var linkNote string

	// 仅正式安装态（.app / .exe）或测试自定义钩子时自动创建软链，避免开发期 go run / /tmp 污染宿主机 PATH
	if m.cliHooks != nil || cliinstall.ShouldAutoInstall(exe) {
		st, err := hooks.install(cliinstall.Options{
			ExecutablePath: exe,
		})
		if err != nil {
			linkErr = "创建 plume 软链失败：" + err.Error()
			log.Printf("[cli] %s", linkErr)
		} else {
			linkPath = st.LinkPath
			if st.InPATH {
				linkNote = fmt.Sprintf("命令入口：%s", st.LinkPath)
			} else {
				linkNote = fmt.Sprintf("命令入口：%s（请将所在目录加入 PATH）", st.LinkPath)
			}
		}
	} else {
		linkNote = "开发运行态已跳过宿主机建链，可直接通过当前二进制运行 CLI"
	}

	modeText := "仅读取与同步"
	if mode == store.CLIAccessOrganize {
		modeText = "允许整理与建规则"
	}
	statusMsg := fmt.Sprintf("已开启（%s）· 监听 %s · %s", modeText, addr, linkNote)

	m.dispatch(func() {
		m.cliAccessMode.Set(mode)
		m.cliListenAddr.Set(addr)
		m.cliLinkPath.Set(linkPath)
		m.cliStatusErr.Set(linkErr)
		m.cliStatusText.Set(statusMsg)
		if savePrefs {
			m.SavePrefs()
		}
	})
}

// StopCLIControl 在应用退出时停掉本地控制服务并清理 plume.run.json（保留用户的软链与偏好以便下次启动自动恢复）。
func (m *MailModel) StopCLIControl() {
	if m == nil {
		return
	}
	m.cliMu.Lock()
	srv := m.cliSrv
	m.cliSrv = nil
	m.cliMu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}
