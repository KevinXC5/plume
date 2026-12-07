# Plume

<p align="center">
  <img src="docs/screenshots/app-icons-showcase.png" alt="Plume macOS 浅色与深色双形态图标" width="540" />
</p>

<p align="center">
  <strong>轻盈如羽，信达瞬息</strong><br/>
  基于 <a href="https://github.com/egoist/mygo">MyGo</a> 纯 Go 零 CGO（<code>CGO_ENABLED=0</code>）打造的现代原生桌面邮件客户端
</p>

---

## 核心特性

- **极致轻量与零高负载**：纯 Go 原生 GPU 渲染（macOS Metal / Windows Direct3D 11），无 Electron 与 Node.js 运行时，macOS 安装包仅约 **16.5 MB**，静置 CPU 占用稳定 **`0.0%`**。
- **Arc UI 美学与低开销微动效**：
  - 全部采用有界阻尼弹簧与 GPU 合成层动画（Magic Move 分段滑块与侧栏浮卡、按钮微缩放回弹、抽屉平滑展开、刷新图标有界 360° 旋转、未读蓝点轻柔消隐），杜绝无限空转动画；
  - 浅色 / 深色零视图树重建毫秒级切换（`⌘⇧D`），并实时联动 macOS 深浅双形态应用图标。
- **全主流邮箱开箱即用**：
  - **Gmail**：16 位应用专用密码零门槛永久接入（`imap.gmail.com:993` / `smtp.gmail.com:465`），免开发者审核与 7 天令牌过期；
  - **QQ 邮箱**：预设 `imap.qq.com:993` / `smtp.qq.com:465`，16 位授权码即连；
  - **网易 163 邮箱**：预设 `imap.163.com:993` / `smtp.163.com:465`，内置 **RFC 2971 `IMAP ID`** 握手彻底绕过 Unsafe Login；
  - **iCloud 邮箱**：预设 `imap.mail.me.com:993` / `smtp.mail.me.com:587`（STARTTLS），App 专用密码即连；
  - **自定义 IMAP / SMTP**：支持任意企业邮箱或自建标准邮局。
- **TLS 握手层 Happy Eyeballs 智能代理竞速**：国内邮局优先直连；海外邮局同时竞速直连与 HTTP CONNECT / SOCKS5 系统代理，直至完整 TLS 握手成功，彻底规避代理节点封锁 993/465 邮件端口导致的 EOF 或超时。
- **现代邮件处理体验**：
  - 统一收件箱、分账号分段视图、原生文件夹与自定义彩色标签树；
  - 单例嵌入式原生安全 HTML 阅读器（禁用脚本防 XSS、外链交由默认浏览器打开、支持一键切换纯文本净读）；
  - 完整中文字符集（UTF-8 / GBK / GB18030 / Big5 / JIS）防乱码解码、附件一键下载保存、发信/回复/回复全部/转发/存草稿、归档与回收站可撤销 Toast、本地秒开缓存、`⌘K` 命令面板与 AI 要点摘要/快捷回复抽屉。
- **系统钥匙串加密与在线签名增量更新**：
  - 授权码与凭据安全存入 macOS Keychain / Windows Credential Manager；
  - 内置 MyGo **Ed25519 签名 + bsdiff 二进制增量更新**，后台自动巡检并静默下载增量补丁，一键重启平滑升级。

---

## 界面预览

### 浅色主界面（Arc UI 三栏布局）

![Plume 浅色主界面](docs/screenshots/plume-light-home.png)

### 深色外观与 AI 智能摘要

![Plume 深色主界面](docs/screenshots/plume-dark-home.png)

### AI 摘要要点与快捷回复建议

![Plume AI 摘要](docs/screenshots/plume-light-ai-reply.png)

### 五合一邮箱接入向导（Gmail / QQ / 163 / iCloud / 自定义 IMAP）

![Plume 邮箱账号管理](docs/screenshots/plume-accounts-dialog.png)

---

## 快捷键一览

| 快捷键 | 功能 |
| --- | --- |
| `⌘ K` | 打开全局命令面板（搜索邮件与快捷动作） |
| `⌘ N` | 撰写新邮件 |
| `⌘ R` | 立即同步所有已连接邮箱 |
| `⌘ ⇧ D` | 切换浅色 / 深色外观（联动 macOS 双形态图标） |
| `⌘ ,` | 打开设置与在线增量更新面板 |
| `⌘ Enter` | 在写信弹窗或快捷回复抽屉中直接发送 |

---

## 本地开发与构建

环境要求：Go 1.27+（全程零 CGO，无需安装 C 编译器）。

```bash
# 运行全部单元测试（含零信号违规校验）
make test

# 运行三平台静态检查与 MyGo 规则检查
make vet

# 本地源码运行
make run

# 以脱敏演示模式运行
CGO_ENABLED=0 go run ./cmd/plume --demo

# 构建本机 macOS .app（输出至 dist/darwin-arm64/Plume.app）
make build-local

# 构建 macOS 双架构（Apple Silicon + Intel）DMG 与签名增量更新产物
make build-macos

# 零 CGO 交叉编译 Windows amd64 安装包与更新产物
make build-win
```

### 图标定制

应用图标源稿位于 `resources/icon-light.svg`、`resources/icon-dark.svg` 与 Apple Icon Composer 包 `resources/AppIcon.icon/`，修改矢量稿后执行 `make icons` 即可同步刷新 1024×1024 PNG 与内嵌双形态图标资源。
