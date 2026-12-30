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

### 本地 CLI（AI 自动化整理邮件）

![Plume 本地 CLI 分级权限设置](docs/screenshots/plume-cli-settings.png)

### 多邮箱管理

![Plume 邮箱账号管理](docs/screenshots/plume-accounts-dialog.png)

---

## 核心特性

### 外观与原生性能

- **双风格界面**：内置「经典简约」与「锤子 OS 轻拟物」两套浅 / 深色主题，可在设置、系统菜单或 `⌘K` 命令面板实时切换。
- **可收起细图标侧栏与列表自定义**：支持将侧边栏一键收起为 `52px` 细图标栏并自动记忆状态（邮件列表无缝融入底层画布，保留写信、全局同步、快捷视图、邮箱单击进收件箱 / 悬停选子文件夹及底部联系人与设置入口，附分层部件微动效与自适应浅 / 深色气泡提示）；支持自定义隐藏发件人头像及切换邮箱颜色标签 / 服务图标。
- **纯 Go 零 CGO 轻量**：macOS（Apple Silicon）安装包仅 `7.6 MB`、Windows 仅 `8.2 MB`，多账号静置 CPU 占用 `0.0%`。
- **低内存与系统适配**：采用虚拟滚动列表、原生 HTML 视图按需挂载与隐藏休眠释放，并适配 macOS 浅 / 深双形态图标与 Windows 11 隐藏标题栏。

### 多邮箱收发与网络

- **统一多账号管理**：支持 Gmail、Outlook / Microsoft 365（OAuth2 PKCE + `XOAUTH2`）、QQ、163、iCloud 及任意 IMAP / SMTP 邮箱，提供统一收件箱、分账号筛选、独立签名与侧栏拖拽排序。
- **微软 OAuth2 接入**：支持个人版 Outlook.com / Hotmail 与 Microsoft 365（默认 `common` 租户，可选自定义租户），通过系统浏览器 PKCE 授权与本地回环回调获取令牌并自动刷新；支持填写自定义 Microsoft Entra Client ID（一次填写即加密持久化复用，亦可通过 `PLUME_OUTLOOK_CLIENT_ID` 环境变量配置）。
- **同步与目录操作**：支持 UID 增量同步、当前目录一键全量同步与后台预同步；支持云端文件夹增删改、批量移动 / 删除、非收件箱一键清空与废纸篓原目录还原。
- **自动分类规则**：支持按发件人与主题关键词配置自动移动规则，兼顾新邮件实时归位与存量邮件一键云端归类。
- **自定义加密方式**：IMAP 与 SMTP 可分别选择 `SSL/TLS`（默认）、`STARTTLS` 或不加密，切换时自动匹配常用端口并保留自定义端口（不加密存在明文传输风险，仅建议在可信网络中使用）。
- **独立网络代理**：支持跟随系统、自定义 HTTP / SOCKS5 代理（含认证与连通性测试）及强制直连，支持国内邮箱直连优先，统一覆盖邮件收发、OAuth 令牌刷新、AI 接口与更新检查。

### 实时推送与后台常驻

- **低功耗实时收信**：内置 IMAP IDLE 实时推送；不支持真 IDLE 的邮箱自动降级为 30 秒轻量长连接保活与未读指纹探查。
- **多端状态一致**：实时同步他端已读、删信与子目录未读标志，批量已读单次提交，断网或重启后自动补发。
- **通知与常驻入口**：关闭窗口自动驻留后台，支持桌面通知直达（含冷启动定位）、macOS 菜单栏未读角标与毛玻璃快捷卡片（含官方深浅色 Logo、验证码复制胶囊、悬停展开式已读 / 删除快捷操作与废纸篓 / 彻底删除浮层菜单）、Dock 菜单、可选隐藏 macOS 程序坞（Dock）图标仅保留菜单栏常驻，以及 Windows 系统托盘。
- **验证码本地识别与一键复制**：纯本地离线毫秒级识别中英文一次性验证码（自动过滤邮箱、订单号、年份与账单金额等误报，并遵循隐私预览开关）；覆盖 macOS 原生系统通知「复制验证码」不抢焦点后台动作、应用内新邮件弹窗、托盘快捷卡片与邮件正文阅读器顶部快捷条。

### 阅读、撰写与通讯录

- **专注阅读与一键退订**：支持会话 / 发件人聚合、安全 HTML 渲染与内嵌图直显、宽表格横向滚动、深色复制自动清洗反色、中文多编码兼容与折角附件卡片；自动识别订阅邮件的退订入口（优先 RFC 8058 One-Click POST、同域二次确认的 `mailto:` 退订与正文页脚退订链接），正文顶部点击即可后台退订（带旋转等待动效、已退订状态持久化、直连与代理双通道 SSRF 防护及需人工确认时的浏览器兜底）。
- **本地草稿**：刷新邮箱或清空缓存时，保留本地草稿及其关联附件。编辑云端草稿时，可重试加载失败的附件或逐个移除失效附件。剩余附件就绪后可发送或另存到本机，另存时保留云端原稿。本机添加的附件仍需保留原文件。
- **高效检索与批处理**：配备云端流式搜索、本地 FTS5 毫秒级全文检索、按字段范围筛选（全部 / 发件人 / 收件人 / 主题 / 正文 / 附件）与联系人快捷点选、全局命令面板（`⌘K` / `Ctrl+K`），以及顶栏多选、`⌘A` 全选与右键批量操作。
- **原生富文本撰写**：按需加载编辑器，支持高保真粘贴 Excel / 网页带格式表格（内联样式、底色、边框与合并单元格）与截图、工具栏排版、默认折叠抄送栏、从已保存联系人多选收件人 / 抄送、独立签名分割线、标准 `cid:` 内嵌图打包及收件人 / 正文 `@` 联系人补全。
- **内置联系人管理**：自动收录往来地址，支持星标、分组标签筛选、一键发信，以及往来邮件回溯与多选批量移至废纸篓 / 彻底删除，并优先参与写信补全排序。

### 内置 AI 助手与本地 CLI

- **广泛模型接入**：内置 DeepSeek、OpenAI、通义千问、智谱 GLM、硅基流动、Moonshot Kimi、OpenRouter、Ollama 本地模型及自定义 OpenAI 兼容接口。
- **便捷配置与自建直连**：支持拉取远端模型列表并搜索单选、API Key 明文切换与延迟测速；本机与局域网自建服务默认直连并支持 HTTP / 免鉴权（HTTP 为明文传输，建议优先使用 HTTPS）。
- **摘要与快捷回复**：可按语言、风格、自动展开与自定义指令，生成自然段落摘要与回复建议。
- **本地 CLI 命令行（AI 自动化整理邮件）**：同一单二进制内置 `plume` CLI，可在「设置 → AI 助手 → 本地 CLI」按需开启（**默认彻底关闭**：不监听本地端口、不建软链；开启后监听 `127.0.0.1` 随机端口配 32 字节随机 Bearer Token 与 `0600` 权限发现文件并自动建链，关闭立即停服并安全校验移除软链）。
  - **分级权限**：支持「关闭」「仅读取与同步」「允许整理与建规则」三档，**永不开放**发信、读写草稿、永久删除邮件或读取账号凭据。
  - **完整整理与全量同步命令**：全部命令支持 `--json` 输出，涵盖 `status` / `accounts` / `folders` / `sync --all`（分页拉齐全部历史邮件到本地缓存）/ `list` / `search` / `show` / `folder create|rename` / `move` / `archive` / `mark` / `trash` / `restore` / `rules list|add|toggle|apply|delete`，批量操作支持 `--stdin` 管道与 `--dry-run` 预演，执行后实时联动刷新界面。

### 缓存、安全与更新

- **SQLite 缓存与空间清理**：基于纯 Go SQLite（WAL + FTS5）持久化缓存、索引与通讯录，正文 zlib 压缩、内嵌图去重存储；支持按体积、附件、时间与废纸篓清理远端邮件（保护红旗邮件）及本地缓存与日志。
- **本地加密与防追踪**：邮箱授权码、OAuth2 令牌、代理密码与各供应商 AI Key 隔离存储，经独立随机主密钥 AES-256-GCM 加密写入本地保险箱（`0600` 权限）；阅读器内置 DOM 净化、随机 CSP Nonce 与防追踪策略。
- **安全增量更新**：支持启动与后台定时检测更新，并通过 Ed25519 验签完成二进制增量升级。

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
| `⌘ \` | `Ctrl + \` | 收起 / 展开侧边栏 |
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
