# Plume AI 开发与发布规范

本文件供维护者与 AI Agent 遵循；面向最终用户的产品说明见 [README.md](README.md)。

## 工程约束

- **全程零 CGO**（`CGO_ENABLED=0`）：所有构建、测试与跨平台编译均须保持 `CGO_ENABLED=0`，不得引入 C 依赖（含纯 Go SQLite 驱动 `modernc.org/sqlite`）；确保 `darwin/arm64`、`darwin/amd64`、`windows/amd64` 三平台静态检查全绿。
- **零高负载动效红线**：严禁在视图树中挂载任何无限循环动画或常驻高频轮询（如常驻 `ui.Spinner` 或帧驱动 Ticker）；所有动效必须为有限时长或自动收敛的阻尼弹簧，确保窗口静置 CPU 保持接近 `0.0%`。
- **MyGo 保留式信号规范**：视图函数仅挂载一次，可变状态通过 `ui.Signal` / `ui.Memo` / `ui.Store` 驱动，跨 goroutine 写入一律经 `win.Update(fn)` 批处理提交；单测必须校验 `Untracked()`、`StaticEffects()`、`OwnedWrites()`、`StoreWrites()` 全部为空，且通过 `go tool mygo vet .`。
- **数据目录与 SQLite 缓存规范**：默认按平台标准目录分离存放配置、缓存与日志（macOS 为 `~/Library/Application Support/Plume`、`~/Library/Caches/Plume`、`~/Library/Logs/Plume`；Windows 为 `%AppData%\Plume`、`%LocalAppData%\Plume`），可通过 `--data-dir` 或 `PLUME_DATA_DIR` 覆盖；邮件离线缓存与全文检索统一使用 `internal/mail/cache_db.go`（纯 Go SQLite WAL + FTS5、HTML 正文 zlib 压缩、内嵌图 256 桶去重存储）。
- **隐私安全底线**：严禁在代码、日志、公开截图（`docs/screenshots/`）、文档或 Git 提交中暴露任何真实邮箱密码、应用专用密码、私人邮件正文或更新私钥；凭据一律通过 `internal/store` 使用独立随机主密钥（`vault.key`，`0600` 权限）AES-256-GCM 加密写入本地保险箱（`vault.enc`，兼容历史系统钥匙串一次性迁移且解密失败严禁覆写），AI API Key 按供应商与服务来源隔离，日志经 `internal/applog.Sanitize` 兜底脱敏。更新脱敏预览截图请使用 `make screenshots`。
- **切勿覆盖 `mygo.App.Version()`**：正式版本号由 `mygo build` 注入供 `mygo.Updater` 匹配 `.delta` 增量补丁，仅在为空或 `"0.0.0"` 时回退设置 `version.Version`。
- **双形态图标体系**：
  - `mygo.json` 通过 `macos.icon`（`resources/AppIcon.icon`）与 `icon`（`resources/icon.png`）配置应用图标，CI 默认在 `macos-26-intel` 上构建 macOS 产物以避开 ARM64 公共池排队并编译含浅/深/Liquid Glass 变体的 `Assets.car`（可通过 `workflow_dispatch` 切换 `macos-26` / `macos-15`）；
  - 正式 `.app` 包运行态直接由 macOS 原生渲染 `Assets.car`（macOS 26+ 保持 Liquid Glass 质感与自动浅/深/着色变体）或 `AppIcon.icns`，[dockicon_darwin.go](internal/ui/dockicon_darwin.go) 仅在无包图标的裸二进制开发态回退使用内置 PNG。
- **顶栏安全区与截图一致性**：macOS `TitleBarHiddenInset` 顶栏中线统一为 `25.5pt`（Windows/Linux 为 `29pt`），红绿灯水平安全区统一通过 `myui.Current().TitleBar()` 动态读取，严禁硬编码旧版红绿灯宽度；`internal/ui/screenshots_test.go` 中的红绿灯为无头离屏手绘，改动顶栏左上角布局须以真机窗口核验为准，并同步保持测试 `SetTitleBar` 与绘制坐标一致。
- **本地草稿保护**：目录同步、UIDVALIDITY 重置与缓存清理必须保留本地草稿、外置正文、内嵌图和关联附件。附件未就绪时拦截发送和另存，允许重试或逐个移除失效附件。另存至本机时保留云端原稿。
- **单二进制本地 CLI 安全边界**：GUI 与 CLI 共用同一 `./cmd/plume` 二进制（Windows CLI 经 `AttachConsole` 附着父控制台）；本地控制服务（`internal/control`，`127.0.0.1:0` + 随机 Bearer Token + `0600` 权限 `plume.run.json`）与命令行软链/`plume.cmd`（`internal/cliinstall`）须保持**默认彻底关闭**，仅由用户在「设置 → AI 助手 → 本地 CLI」显式开启时建链启动，切回关闭时立即停服、删发现文件并验身后安全移除软链；CLI 仅面向 AI 整理邮件（`readonly` / `organize` 分级），严禁暴露发信、草稿、永久删除、改账号或凭据导出接口。

## 端到端测试与真机验收规范

涉及界面交互、窗口与弹窗生命周期、原生菜单、剪贴板复制粘贴、WebView 渲染或 JS↔Go 桥接的改动，不能仅靠常规单元测试，须按以下三层使用 MyGo 自带测试与自动化工具完成真机验收（均支持无前台/锁屏态运行，无需系统辅助功能权限）：

1. **无头视图单元测试**（`mygo/ui.NewTester`）：覆盖布局、状态流转、快捷键、右键菜单与信号违规检查（`Untracked`/`StaticEffects`/`OwnedWrites`/`StoreWrites`），通过 `make test` 执行。
2. **真机窗口自动化验证**（`plugins/automation`）：使用 `-tags e2e` 构建临时二进制并挂载 Unix 域套接字（`cmd/plume/automation_e2e.go`，正式发布构建自动排除），按本次改动路径用 `mygo-automation` 驱动 `open` / `windows` / `snapshot` / `click` / `press` / `menu` / `screenshot` 并视觉核验截图：
   - `CGO_ENABLED=0 go build -tags e2e -o /tmp/plume-e2e ./cmd/plume`
   - `MYGO_AUTOMATION=/tmp/plume-e2e.sock /tmp/plume-e2e --data-dir /tmp/plume-e2e-data`
3. **真实原生 WebView 端到端测试**：通过 `make test-e2e` 在真实系统 WebView（macOS WKWebView / Windows WebView2）中实测阅读器与写信富文本编辑器的 DOM 渲染、深浅色切换、`copy`/`paste` 富文本与表格清洗、`/inline-img/` 私有协议内嵌图、`window.mygo.call` IPC 桥接以及外发 MIME 往返闭环（参考 `internal/ui/compose_webview_e2e_test.go`）。
4. **隔离与清理底线**：所有真机测试必须使用独立临时 `--data-dir` 与 `ProviderDemo` 脱敏数据，严禁读写用户真实配置/缓存目录或触发真实外发；测试结束后立即退出测试进程并清理 `/tmp/plume-e2e*` 临时二进制、数据目录与套接字文件。

## 标准校验命令

固定校验命令统一维护在 [Makefile](Makefile) 中：

```bash
make check     # 依次执行三平台静态检查、单元测试与真机 WebView 端到端测试
make vet       # 仅执行三平台 go vet、-tags e2e 检查与 mygo vet
make test      # 仅执行单元测试（make test-e2e 仅跑真机 WebView 测试）
```

## 自动发布与在线增量更新

发布由 `.github/workflows/release.yml` 全自动完成：
1. **发版前核对并更新文档**：同步检查并更新 `README.md`、`AGENTS.md`，并保持 `mygo.json` 与 `internal/version/version.go` 版本号一致；若界面、核心功能、快捷键、更新策略或包体积有变化，一并更新对应说明，必要时运行 `make screenshots` 刷新 `docs/screenshots/` 下的脱敏预览截图。
2. 确认仓库 Secrets 已配置 `DEEPSEEK_API_KEY`（调用 `deepseek-flash` 自动生成面向用户的中文更新日志，并自动提取本版本合并的外部社区 PR 在对应更新条目末尾致谢）与 `MYGO_UPDATER_PRIVATE_KEY`（与 `mygo.json` 中 `updates.publicKey` 配对的 Ed25519 私钥，本地由 `go tool mygo keygen` 生成并保存在 `~/Library/Application Support/mygo/update-keys/mygo-update.key`）。
3. 推送语义化标签 `git tag vX.Y.Z && git push origin vX.Y.Z` 触发全自动测试、三平台打包（`darwin/arm64`、`darwin/amd64`、`windows/amd64`）、Ed25519 签名 `.tar.gz` 与 `.delta` 增量补丁生成、完整性校验、`checksums.txt` 与正式 Release 发布；也支持通过 `workflow_dispatch` 指定已有标签与 `macos_runner`（默认 `macos-26-intel`，可选 `macos-26` / `macos-15` / `macos-15-intel`）手动重跑。
4. **发版流水线按 Job 粒度 Fail-Fast 监听**：监控发版进度时**禁止直接使用 `gh run watch`**（它会等并发的 macOS 构建全部跑完才退出，导致 `check` 等早期 job 失败后迟迟无法感知），也**禁止使用短定时器反复唤醒轮询**（会在会话里不断刷屏「后台任务结束」）；须用**单个静默后台轮询脚本**持续监控 `repos/KevinXC5/plume/actions/runs/<run_id>/jobs`（带单次网络抖动重试），仅在任一 job 出现 `failure` / `timed_out` / `cancelled` 或整条流水线 `completed` 时退出返回（全程只回调一次）；一旦任一 job 失败，立即通过 `https://api.github.com/repos/KevinXC5/plume/actions/jobs/<job_id>/logs` 拉取失败日志（无需等整个 run 结束）、第一时间取消仍在跑的无效构建并汇报修复；全部 job 绿灯后再核验 Release 产物齐全。
