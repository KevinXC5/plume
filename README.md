# Plume

<p align="center">
  <img src="docs/screenshots/app-icons-showcase.png" alt="Plume macOS 浅色与深色双形态图标" width="540" />
</p>

<p align="center">
  <strong>轻盈如羽，信达瞬息</strong>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-GPLv3-blue.svg" alt="License: GPL-3.0" /></a>
</p>

Plume 是一款基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生桌面邮件客户端，支持 macOS 与 Windows。它不依赖 Electron 与 Chromium，在保持极低内存与静置零 CPU 占用的同时，提供清晰克制的读写体验、多邮箱统一管理、空间清理与内置 AI 摘要。

---

## 界面预览

### 浅色主界面

![Plume 浅色主界面](docs/screenshots/plume-light-home.png)

### 深色外观

![Plume 深色主界面](docs/screenshots/plume-dark-home.png)

### AI 摘要与快捷回复

![Plume AI 摘要](docs/screenshots/plume-light-ai-reply.png)

### 多邮箱管理

![Plume 邮箱账号管理](docs/screenshots/plume-accounts-dialog.png)

---

## 核心特性

- **原生轻量**：纯 Go 原生渲染，macOS 安装包仅 `5.8 MB`，多账号静置 CPU 占用 `0.0%`，长时间浏览图文邮件内存保持平稳。
- **多邮箱统一收发**：支持 Gmail、QQ、163、iCloud 及任意自定义 IMAP/SMTP 邮箱；提供统一收件箱、分账号筛选、自定义文件夹同步与未读角标、侧栏邮箱拖动排序。
- **专注的阅读与撰写**：支持安全 HTML 邮件阅读、宽表格横向滚动、纯文本切换、中文多编码兼容、本地附件收发与一键下载、往来联系人记录查看、右键菜单及全局命令面板（`⌘K`）。
- **AI 助手**：支持 DeepSeek、OpenAI、通义千问、智谱 GLM、OpenRouter、Ollama 本地模型及自定义 OpenAI 兼容接口；支持拉取远端模型列表与延迟测速，可按语言与风格生成自然段落摘要与回复建议。
- **邮箱空间清理**：支持按大文件、含附件、全部邮件、废纸篓与时间范围筛选清理远端邮件，内置红旗邮件保护及本地缓存、日志清理。
- **隐私安全与在线更新**：邮箱授权码与 API Key 存入系统钥匙串（macOS Keychain / Windows Credential Manager）；支持后台定时检查与 Ed25519 签名增量更新，可自由选择自动下载或仅检测提醒。

---

## 性能实测

以下数据采样自 Apple Silicon Mac（2560 Retina 窗口），同时接入 4 个真实 IMAP 邮箱（350+ 封邮件，含 112 封带内嵌图片的大体积 HTML 邮件）并保持实时推送连接，使用系统原生 `vmmap` 与 `ps` 测得：

| 指标 | 实测数据 | 说明 |
| --- | --- | --- |
| **安装包体积** | **`5.8 MB`** | macOS DMG 体积（解压后 `.app` 约 `18.1 MB`） |
| **静置 CPU 占用** | **`0.0%`** | 无后台高频轮询与常驻循环动画，静置时自动休眠 |
| **物理内存占用** | **`169 MB`** | 包含 Retina 窗口显存表面与原生 HTML 视图 |
| **正文内存管理** | **按需加载** | 超过 `24 KB` 的 HTML 正文独立缓存，切换邮件后即时释放内存 |

---

## 快捷键

| 快捷键 | 功能 |
| --- | --- |
| `⌘ K` | 打开命令面板 |
| `⌘ N` | 撰写新邮件 |
| `⌘ R` | 同步所有邮箱 |
| `⌘ ⇧ D` | 切换浅色 / 深色外观 |
| `⌘ ,` | 打开设置 |
| `⌘ Enter` | 发送邮件 |

---

## 本地开发与构建

环境要求：Go 1.27+（全程 `CGO_ENABLED=0`，无需 C 编译器）。

```bash
# 运行全部单元测试
make test

# 运行三平台静态检查与 MyGo 检查
make vet

# 本地源码运行
make run

# 以演示模式运行
CGO_ENABLED=0 go run ./cmd/plume --demo

# 构建本机 macOS .app（输出至 dist/darwin-arm64/Plume.app）
make build-local

# 构建 macOS 双架构 DMG 与签名更新包
make build-macos

# 交叉编译 Windows amd64 安装包与更新包
make build-win
```

---

## 开源协议

本项目基于 [GNU General Public License v3.0](LICENSE)（GPL-3.0）协议开源。你可以自由使用、学习与修改本项目源码；若对外分发修改后的版本或衍生作品，须同样遵循 GPL-3.0 协议并公开对应源代码。
