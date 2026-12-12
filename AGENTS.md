# Plume AI 开发与发布规范

本文件供维护者与 AI Agent 遵循；面向最终用户的产品说明见 [README.md](README.md)。

## 工程约束

- **全程零 CGO**（`CGO_ENABLED=0`）：所有构建、测试与跨平台编译均须保持 `CGO_ENABLED=0`，不得引入 C 依赖（含纯 Go SQLite 驱动 `modernc.org/sqlite`）；确保 `darwin/arm64`、`darwin/amd64`、`windows/amd64` 三平台静态检查全绿。
- **零高负载动效红线**：严禁在视图树中挂载任何无限循环动画或常驻高频轮询（如常驻 `ui.Spinner` 或帧驱动 Ticker）；所有动效必须为有限时长或自动收敛的阻尼弹簧，确保窗口静置 CPU 保持接近 `0.0%`。
- **MyGo 保留式信号规范**：视图函数仅挂载一次，可变状态通过 `ui.Signal` / `ui.Memo` / `ui.Store` 驱动，跨 goroutine 写入一律经 `win.Update(fn)` 批处理提交；单测必须校验 `Untracked()`、`StaticEffects()`、`OwnedWrites()`、`StoreWrites()` 全部为空，且通过 `go tool mygo vet .`。
- **数据目录与 SQLite 缓存规范**：默认按平台标准目录分离存放配置、缓存与日志（macOS 为 `~/Library/Application Support/Plume`、`~/Library/Caches/Plume`、`~/Library/Logs/Plume`；Windows 为 `%AppData%\Plume`、`%LocalAppData%\Plume`），可通过 `--data-dir` 或 `PLUME_DATA_DIR` 覆盖；邮件离线缓存与全文检索统一使用 `internal/mail/cache_db.go`（纯 Go SQLite WAL + FTS5、HTML 正文 zlib 压缩、内嵌图 256 桶去重存储）。
- **隐私安全底线**：严禁在代码、日志、公开截图（`docs/screenshots/`）、文档或 Git 提交中暴露任何真实邮箱密码、应用专用密码、私人邮件正文或更新私钥；凭据一律通过 `internal/store` 使用独立随机主密钥（`vault.key`，`0600` 权限）AES-256-GCM 加密写入本地保险箱（`vault.enc`，兼容历史系统钥匙串一次性迁移且解密失败严禁覆写），AI API Key 按供应商与服务来源隔离，日志经 `internal/applog.Sanitize` 兜底脱敏。更新脱敏预览截图请使用 `PLUME_GEN_SHOTS=1 CGO_ENABLED=0 go test -run TestGenerateDemoScreenshots ./internal/ui`。
- **切勿覆盖 `mygo.App.Version()`**：正式版本号由 `mygo build` 注入供 `mygo.Updater` 匹配 `.delta` 增量补丁，仅在为空或 `"0.0.0"` 时回退设置 `version.Version`。
- **双形态图标体系**：
  - `mygo.json` 通过 `macos.icon`（`resources/AppIcon.icon`）与 `icon`（`resources/icon.png`）配置应用图标，CI 默认在 `macos-15` 上构建 macOS 产物（可通过 `workflow_dispatch` 切换 `macos-26` 以编译含浅/深/Liquid Glass 变体的 `Assets.car`）；
  - 运行时通过 `internal/ui/dockicon_darwin.go`（`purego/objc`）随深浅主题实时同步 Dock 图标。

## 标准校验命令

```bash
CGO_ENABLED=0 go test -v ./internal/... ./cmd/...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet ./internal/... ./cmd/...
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go vet ./internal/... ./cmd/...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/... ./cmd/...
CGO_ENABLED=0 go tool mygo vet .
```

## 自动发布与在线增量更新

发布由 `.github/workflows/release.yml` 全自动完成（对标 `flyshadow-bar`）：
1. **发版前核对并更新文档**：同步检查并更新 `README.md`、`AGENTS.md`、`.github/release-notes.md` 与 `mygo.json` 版本号；若界面、核心功能、快捷键、更新策略或包体积有变化，一并更新对应说明，必要时运行 `PLUME_GEN_SHOTS=1 CGO_ENABLED=0 go test -run TestGenerateDemoScreenshots ./internal/ui` 刷新 `docs/screenshots/` 下的脱敏预览截图。
2. 确认仓库 Secrets 已配置 `DEEPSEEK_API_KEY`（调用 `deepseek-v4-flash` 自动生成面向用户的中文更新日志）与 `MYGO_UPDATER_PRIVATE_KEY`（与 `mygo.json` 中 `updates.publicKey` 配对的 Ed25519 私钥，本地由 `go tool mygo keygen` 生成并保存在 `~/Library/Application Support/mygo/update-keys/mygo-update.key`）。
3. 推送语义化标签 `git tag vX.Y.Z && git push origin vX.Y.Z` 触发全自动测试、三平台打包（`darwin/arm64`、`darwin/amd64`、`windows/amd64`）、Ed25519 签名 `.tar.gz` 与 `.delta` 增量补丁生成、完整性校验、`checksums.txt` 与正式 Release 发布；也支持通过 `workflow_dispatch` 指定已有标签与 `macos_runner`（默认 `macos-15`，可选 `macos-26` / `macos-15-intel`）手动重跑。
