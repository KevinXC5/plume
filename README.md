<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="resources/icon-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="resources/icon-light.png" />
  <img src="resources/icon.png" alt="Plume" width="128" />
</picture>

# Plume

**轻盈如羽，信达瞬息**

基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生桌面邮件客户端，支持 macOS 与 Windows。  
告别 Electron 与 Tauri 套壳，以极低内存与静置零 CPU 占用，提供清晰克制的读写体验、多邮箱统一管理、空间清理与内置 AI 摘要。

[官网](https://kevinxc5.github.io/plume-site/) · [下载](https://github.com/KevinXC5/plume/releases/latest) · [功能](#核心特性) · [反馈](https://github.com/KevinXC5/plume/issues)

[![Release](https://img.shields.io/github/v/release/KevinXC5/plume?label=Release&color=0ea5e9&style=flat-square)](https://github.com/KevinXC5/plume/releases/latest)
![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?logo=go&logoColor=white&style=flat-square)
![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows-64748b?style=flat-square)
[![UI](https://img.shields.io/badge/UI-MyGo%20Native-6366f1?style=flat-square)](https://github.com/egoist/mygo)
[![License](https://img.shields.io/badge/License-GPL--3.0-2563eb?style=flat-square)](LICENSE)

</div>

---

## 界面预览

### 浅色主界面

![Plume 浅色主界面](docs/screenshots/plume-light-home.png)

### 会话聚合与附件卡片

![Plume 会话聚合与精工附件卡片](docs/screenshots/plume-light-aggregate-attachments.png)

### 深色外观与发件人聚合

![Plume 深色主界面](docs/screenshots/plume-dark-home.png)

### 锤子 OS 轻拟物主题（浅色 / 深色 / 双风格切换）

除默认经典简约外观外，内置高保真 **锤子 OS 轻拟物** 工业设计风格（暖象牙纸白压纹 / 纯正中性炭黑拉丝、微凹输入槽、微凸实体键帽、机械凹陷锁定态、精工树脂铭牌标签与标志性发光蓝灯拨动开关），可在「设置 → 通用与外观」、菜单栏或 `⌘K` 命令面板中一键实时切换。

![Plume 锤子 OS 浅色主界面](docs/screenshots/plume-smartisan-light-home.png)

![Plume 锤子 OS 深色主界面](docs/screenshots/plume-smartisan-dark-home.png)

![Plume 双风格可视化切换](docs/screenshots/plume-smartisan-settings.png)

### AI 摘要与快捷回复

![Plume AI 摘要](docs/screenshots/plume-light-ai-reply.png)

### AI 助手与模型配置

![Plume AI 助手与模型配置](docs/screenshots/plume-ai-settings.png)

### 多邮箱管理

![Plume 邮箱账号管理](docs/screenshots/plume-accounts-dialog.png)

---

## 核心特性

- **双界面风格与原生轻量**：默认提供清爽克制的**经典简约**外观，并内置完整打磨的 **锤子 OS 轻拟物** 主题（支持浅色暖象牙压纹与深色炭黑拉丝、微凹文本框、微凸实体键帽、机械凹陷 Chip、精工铭牌标签与发光蓝灯立体拨动开关），可在「设置 → 通用与外观」双预览卡片、系统菜单与命令面板中随时切换；纯 Go 零 CGO 原生渲染，macOS（Apple Silicon）安装包仅 `7.6 MB`、Windows 安装包仅 `8.2 MB`，多账号静置 CPU 占用 `0.0%`；邮件列表采用虚拟滚动仅挂载可视区域，原生 HTML 视图按需创建、无盘内存会话隔离、大图自动轮换回收且窗口隐藏/最小化自动休眠释放；原生适配 macOS 浅色 / 深色双形态图标与 Windows 11 隐藏标题栏布局。
- **多邮箱统一收发与独立网络代理**：支持 Gmail、QQ、163、iCloud 及任意自定义 IMAP/SMTP 邮箱，提供品牌 Logo 卡片快速接入、统一收件箱、分账号筛选、多账号独立邮件签名、UID 轻量增量同步、当前文件夹一键全量同步（支持实时进度与随时停止）与全文件夹后台预同步、云端文件夹新建/重命名/删除、非收件箱目录二次确认一键清空（支持移至废纸篓或彻底删除）、侧栏邮箱与文件夹拖动排序、单封/多选批量云端移动与批量删除、按发件人与主题关键词自动分类移动规则（支持存量一键云端归类与新邮件实时自动归位）、自定义文件夹未读角标及废纸篓原目录还原；内置独立的「网络代理」设置，支持跟随系统、自定义 HTTP/SOCKS5 代理（含认证与连通性探测）与强制直连模式，支持国内邮箱直连优先，并统一覆盖邮件收发、海外 AI 接口与更新检查。
- **自定义邮箱加密方式**：IMAP 收信和 SMTP 发信可分别选择 SSL/TLS（默认）、STARTTLS 或不加密。切换时自动匹配常用端口，保留手动设置的非标准端口。不加密会使密码和邮件内容面临被截获的风险，仅建议在可信网络中按需使用。
- **实时推送与多端状态同步**：内置 IMAP IDLE 实时推送（不支持真 IDLE 的邮箱自动走 30 秒轻量长连接 NOOP 与未读指纹探查），实时同步他端已读、删信与窗口外/自定义未读子目录标志，批量已读单次云端提交并支持断网重启持久化自动补发；关闭窗口自动隐藏至后台常驻，支持系统桌面（含跨重启与冷启动定位跳转）与应用内新邮件通知，以及 macOS 菜单栏未读角标与原生毛玻璃快捷弹窗卡片、Dock 菜单和 Windows 系统托盘实时未读展示。
- **专注的阅读、撰写与联系人管理**：支持会话与发件人聚合、阅读区折叠手风琴卡片、安全 HTML 邮件阅读、内嵌图片直显、宽表格横向滚动、纯文本切换与划词复制、复制自动清洗深色反色并保真表格与内嵌图、中文多编码兼容、折角文档风附件卡片（支持悬停快捷复制、另存为与右键定位）、顶栏一键多选与 `⌘A` 全选及右键批量操作；撰写与回复内置按需创建的原生富文本编辑器，支持粘贴表格与截图、工具栏格式化、独立水平分割线签名、标准 `cid:` 内嵌图打包以及收件人/正文 `@` 联系人补全；内置独立的「联系人」通讯录管理（侧栏与 `⌘K` 入口），支持收发自动收录、手动增删改、星标与分组标签筛选、一键发信、双向往来邮件查看及写信补全优先排序，并配备云端流式搜索、本地 FTS5 毫秒级全文检索与全局命令面板（`⌘K` / `Ctrl+K`）。
- **AI 助手**：内置 DeepSeek、OpenAI、通义千问、智谱 GLM、硅基流动、Moonshot Kimi、OpenRouter、Ollama 本地模型及自定义 OpenAI 兼容接口。自建服务支持 HTTP 地址，本机和局域网模型默认直连，服务端无需认证时可留空 API Key。HTTP 会明文传输请求内容和凭据，建议优先使用 HTTPS。设置页分为「模型供应商」与「通用设置」双标签，支持拉取全量远端模型并在定高可搜索列表中单选、API Key 明文切换与延迟测速，可按语言、风格、自动展开与自定义补充指令生成自然段落摘要与回复建议。
- **SQLite 本地缓存与空间清理**：基于纯 Go SQLite（WAL + FTS5）持久化邮件缓存、全文索引与通讯录联系人，HTML 正文经 zlib 压缩按需读取，内嵌图片按 256 桶去重落盘，配置、缓存与日志按平台标准目录分离且支持一键打开存储目录；空间清理中心支持按大文件、含附件、全部邮件、废纸篓与时间范围筛选清理远端邮件，内置红旗邮件保护及本地缓存、日志清理。
- **隐私安全与在线更新**：邮箱授权码、代理密码与 AI API Key（按供应商与服务来源独立隔离）经独立随机主密钥 AES-256-GCM 加密存入本地保险箱（`0600` 权限，损坏防覆写且兼容历史系统钥匙串自动迁移）；HTML 邮件阅读器采用标准 DOM 净化、随机 CSP Nonce 与严格防追踪策略；支持启动与每 5 分钟后台定时检测及 Ed25519 密码学验签的二进制增量更新。

---

## 性能实测

以下数据采样自 Apple Silicon Mac（Retina 高分屏大窗口），同时接入 3 个真实 IMAP 邮箱（1,700+ 封邮件，含 450+ 张内嵌大图）并保持实时推送连接，使用系统原生 `vmmap` 与 `ps` 测得（安装包体积对应最新正式发布包）：

| 指标 | 实测数据 | 说明 |
| --- | --- | --- |
| **安装包体积** | **`7.6 MB`** | macOS Apple Silicon DMG（Intel DMG `8.8 MB`，Windows 安装包 `8.2 MB`） |
| **静置 CPU 占用** | **`0.0%`** | 无后台高频轮询与常驻循环动画，静置同步无变更时零重绘 |
| **物理内存占用** | **主进程 `~150 MB`（Go 堆 `~48 MB`）** | 虚拟滚动列表 + `96 MB` Go 堆软上限；WebView 按需创建、无盘内存会话、隐藏休眠自动释放 |
| **正文与缓存管理** | **SQLite 按需加载与收缩** | 纯 Go SQLite（WAL + FTS5）存储，HTML 正文 zlib 压缩按需读取，内嵌图 256 桶去重，休眠与同步后自动收缩页缓存 |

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
| `⌘ ⌫` | `Ctrl + Backspace` | 删除当前选中 / 已多选邮件 |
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
