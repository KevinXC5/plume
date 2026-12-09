# Plume

<p align="center">
  <img src="docs/screenshots/app-icons-showcase.png" alt="Plume macOS 浅色与深色双形态图标" width="540" />
</p>

<p align="center">
  <strong>轻盈如羽，信达瞬息</strong>
</p>

<p align="center">
  <a href="https://kevinxc5.github.io/plume-site/"><img src="https://img.shields.io/badge/%E5%AE%98%E6%96%B9%E7%BD%91%E7%AB%99-Plume-4f46e5.svg" alt="官方网站" /></a>
  <a href="https://github.com/KevinXC5/plume/releases/latest"><img src="https://img.shields.io/github/v/release/KevinXC5/plume?label=%E6%9C%80%E6%96%B0%E7%89%88%E6%9C%AC&color=0ea5e9" alt="最新版本" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-GPLv3-blue.svg" alt="License: GPL-3.0" /></a>
</p>

<p align="center">
  <a href="https://kevinxc5.github.io/plume-site/">官方网站</a> ·
  <a href="https://github.com/KevinXC5/plume/releases/latest">下载安装包</a> ·
  <a href="https://github.com/KevinXC5/plume/issues">问题反馈</a>
</p>

Plume 是一款基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生桌面邮件客户端，支持 macOS 与 Windows。它告别 Electron 与 Tauri 套壳，不依赖 Chromium 与系统 WebView，在保持极低内存与静置零 CPU 占用的同时，提供清晰克制的读写体验、多邮箱统一管理、空间清理与内置 AI 摘要。

> **官方网站**：[https://kevinxc5.github.io/plume-site/](https://kevinxc5.github.io/plume-site/)（查看功能介绍、性能实测与全平台下载）

---

## 界面预览

### 浅色主界面

![Plume 浅色主界面](docs/screenshots/plume-light-home.png)

### 会话聚合与附件卡片

![Plume 会话聚合与精工附件卡片](docs/screenshots/plume-light-aggregate-attachments.png)

### 深色外观与发件人聚合

![Plume 深色主界面](docs/screenshots/plume-dark-home.png)

### AI 摘要与快捷回复

![Plume AI 摘要](docs/screenshots/plume-light-ai-reply.png)

### AI 助手与模型配置

![Plume AI 助手与模型配置](docs/screenshots/plume-ai-settings.png)

### 多邮箱管理

![Plume 邮箱账号管理](docs/screenshots/plume-accounts-dialog.png)

---

## 核心特性

- **原生轻量**：纯 Go 零 CGO 原生渲染，macOS（Apple Silicon）安装包仅 `7.3 MB`、Windows 安装包仅 `7.8 MB`，多账号静置 CPU 占用 `0.0%`；原生适配 macOS 浅色 / 深色双形态图标与 Windows 11 隐藏标题栏布局。
- **多邮箱统一收发**：支持 Gmail、QQ、163、iCloud 及任意自定义 IMAP/SMTP 邮箱，提供品牌 Logo 卡片快速接入、统一收件箱、分账号筛选、多账号独立邮件签名、UID 轻量增量同步、当前文件夹一键全量同步（支持实时进度与随时停止）与全文件夹后台预同步、云端文件夹新建/重命名/删除、非收件箱目录二次确认一键清空（支持移至废纸篓或彻底删除）、侧栏邮箱与文件夹拖动排序、单封/多选批量云端移动与批量删除、按发件人与主题关键词自动分类移动规则（支持存量一键云端归类与新邮件实时自动归位）、自定义文件夹未读角标及废纸篓原目录还原。
- **实时推送与桌面常驻**：内置 IMAP IDLE 实时推送，关闭窗口自动隐藏至后台常驻，支持系统桌面与应用内新邮件通知，以及 macOS 菜单栏未读角标与原生毛玻璃快捷弹窗卡片、Dock 菜单和 Windows 系统托盘实时未读展示。
- **专注的阅读与撰写**：支持会话与发件人聚合、阅读区折叠手风琴卡片、安全 HTML 邮件阅读、内嵌图片直显、宽表格横向滚动、纯文本切换、中文多编码兼容、折角文档风附件卡片（支持悬停快捷复制、另存为与右键定位）、往来联系人记录查看、顶栏一键多选与 `⌘A` 全选及右键批量操作、撰写窗口发件人下拉选择、独立水平分割线签名、回复/转发无损保留原 HTML 表格排版与 Markdown 工具栏、`@` 联系人补全、云端流式搜索与本地 FTS5 毫秒级全文检索、全局命令面板（`⌘K` / `Ctrl+K`）。
- **AI 助手**：内置 DeepSeek、OpenAI、通义千问、智谱 GLM、硅基流动、Moonshot Kimi、OpenRouter、Ollama 本地模型及自定义 OpenAI 兼容接口；设置页分为「模型供应商」与「通用设置」双标签，支持拉取全量远端模型并在定高可搜索列表中单选、API Key 明文切换与延迟测速，可按语言、风格、自动展开与自定义补充指令生成自然段落摘要与回复建议。
- **SQLite 本地缓存与空间清理**：基于纯 Go SQLite（WAL + FTS5）持久化邮件缓存与全文索引，HTML 正文经 zlib 压缩按需读取，内嵌图片按 256 桶去重落盘，配置、缓存与日志按平台标准目录分离且支持一键打开存储目录；空间清理中心支持按大文件、含附件、全部邮件、废纸篓与时间范围筛选清理远端邮件，内置红旗邮件保护及本地缓存、日志清理。
- **隐私安全与在线更新**：邮箱授权码与 API Key 存入系统钥匙串（macOS Keychain / Windows Credential Manager）并支持本地加密保险箱回退；支持启动与每 5 分钟后台定时检测及 Ed25519 签名二进制增量更新，可在「设置 → 关于」中自由选择自动更新并重启、自动静默下载、仅检测提醒或手动检查。

---

## 性能实测

以下数据采样自 Apple Silicon Mac（2560 Retina 窗口），同时接入 4 个真实 IMAP 邮箱（350+ 封邮件，含 112 封带内嵌图片的大体积 HTML 邮件）并保持实时推送连接，使用系统原生 `vmmap` 与 `ps` 测得（安装包体积对应最新正式发布包）：

| 指标 | 实测数据 | 说明 |
| --- | --- | --- |
| **安装包体积** | **`7.3 MB`** | macOS Apple Silicon DMG（Intel DMG `8.2 MB`，Windows 安装包 `7.8 MB`） |
| **静置 CPU 占用** | **`0.0%`** | 无后台高频轮询与常驻循环动画，静置时自动休眠 |
| **物理内存占用** | **`169 MB`** | 包含 Retina 窗口显存表面与原生 HTML 视图，Go 堆软上限控制为 `160 MB` |
| **正文与缓存管理** | **SQLite 按需加载** | 纯 Go SQLite（WAL + FTS5）存储，HTML 正文 zlib 压缩按需读取，内嵌图 256 桶去重存储 |

---

## 快捷键

| macOS | Windows | 功能 |
| --- | --- | --- |
| `⌘ K` | `Ctrl + K` | 打开命令面板 |
| `⌘ N` | `Ctrl + N` | 撰写新邮件 |
| `⌘ R` | `Ctrl + R` | 同步所有邮箱 |
| `⌘ ⇧ D` | `Ctrl + Shift + D` | 切换浅色 / 深色外观 |
| `⌘ ,` | `Ctrl + ,` | 打开 / 关闭设置 |
| `⌘ Enter` | `Ctrl + Enter` | 发送邮件（撰写正文时） |
| `⌘ W` | `Ctrl + W` | 隐藏主窗口至后台常驻 |
| `⌘ Q` | `Ctrl + Q` | 退出 Plume |
| `⌘ A` | `Ctrl + A` | 全选当前文件夹邮件 |
| `Esc` | `Esc` | 清空邮件多选 / 关闭弹窗 |

---

## 本地开发与构建

环境要求：Go 1.27+（全程 `CGO_ENABLED=0`，无需 C 编译器）。

```bash
# 运行全部单元测试
make test

# 运行三平台静态检查与 MyGo 检查
make vet

# 本地源码运行（支持 --demo、--dark、--data-dir 参数）
make run

# 以脱敏演示模式运行
CGO_ENABLED=0 go run ./cmd/plume --demo

# 构建本机应用（macOS 输出至 dist/darwin-arm64/Plume.app）
make build-local

# 构建 macOS 双架构 DMG 与签名更新包
make build-macos

# 交叉编译 Windows amd64 安装包与更新包
make build-win

# 本地一键构建全平台（macOS 双架构 + Windows amd64）产物
make release-local
```

---

## 开源协议

本项目基于 [GNU General Public License v3.0](LICENSE)（GPL-3.0）协议开源。你可以自由使用、学习与修改本项目源码；若对外分发修改后的版本或衍生作品，须同样遵循 GPL-3.0 协议并公开对应源代码。
