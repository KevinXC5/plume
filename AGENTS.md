# Plume AI 开发与发布规范

本文件供维护者与 AI Agent 遵循；面向最终用户的产品说明见 [README.md](README.md)。

## 工程约束

- **全程零 CGO（`CGO_ENABLED=0`）**：所有构建、测试与跨平台编译均须保持 `CGO_ENABLED=0`，不得引入 C 依赖；确保 `darwin/arm64`、`darwin/amd64`、`windows/amd64` 三平台静态检查全绿。
- **零高负载动效红线**：严禁在视图树中挂载任何无限循环动画或常驻高频轮询（如常驻 `ui.Spinner` 或帧驱动 Ticker）；所有动效必须为有限时长或自动收敛的阻尼弹簧，确保窗口静置 CPU 保持接近 `0.0%`。
- **MyGo 保留式信号规范**：视图函数仅挂载一次，可变状态通过 `ui.Signal` / `ui.Memo` / `ui.Store` 驱动，跨 goroutine 写入一律经 `win.Update(fn)` 批处理提交；单测必须校验 `Untracked()`、`StaticEffects()`、`OwnedWrites()`、`StoreWrites()` 全部为空，且通过 `go tool mygo vet .`。
- **隐私安全底线**：严禁在代码、日志、公开截图（`docs/screenshots/`）、文档或 Git 提交中暴露任何真实邮箱密码、应用专用密码、私人邮件正文或更新私钥；凭据一律通过 `internal/store` 写入系统钥匙串（`mygo.Secrets`），日志经 `internal/applog.Sanitize` 兜底脱敏。
- **切勿覆盖 `mygo.App.Version()`**：正式版本号由 `mygo build` 注入供 `mygo.Updater` 匹配 `.delta` 增量补丁，仅在为空或 `"0.0.0"` 时回退设置 `version.Version`。
- **双形态图标体系**：
  - CI 在 `macos-26` 上通过 `mygo.json` 的 `macos.icon` (`resources/AppIcon.icon`) 自动编译含浅/深/Liquid Glass 变体的 `Assets.car`；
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
1. 确认仓库 Secrets 已配置 `DEEPSEEK_API_KEY` 与 `MYGO_UPDATER_PRIVATE_KEY`（与 `mygo.json` 中 `updates.publicKey` 配对的 Ed25519 私钥，本地由 `go tool mygo keygen` 生成并保存在 `~/Library/Application Support/mygo/update-keys/mygo-update.key`）。
2. 推送语义化标签 `git tag vX.Y.Z && git push origin vX.Y.Z` 触发全自动测试、三平台打包（`darwin/arm64`、`darwin/amd64`、`windows/amd64`）、Ed25519 签名 `.tar.gz` 与 `.delta` 增量补丁生成、完整性校验、`checksums.txt` 与正式 Release 发布。
