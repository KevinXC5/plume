APP_NAME := plume
GITHUB_REPO := KevinXC5/plume
VERSION_PKG := github.com/KevinXC5/plume/internal/version

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

BASE_LDFLAGS := \
	-X $(VERSION_PKG).Version=$(VERSION) \
	-X $(VERSION_PKG).Commit=$(COMMIT) \
	-X $(VERSION_PKG).BuildDate=$(BUILD_DATE) \
	-X $(VERSION_PKG).GithubRepo=$(GITHUB_REPO)

BIN_DIR := bin
DIST_DIR := dist

.PHONY: build run test test-e2e vet check screenshots build-local build-macos build-win app win release-local icons clean

build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -ldflags "$(BASE_LDFLAGS)" -o $(BIN_DIR)/$(APP_NAME) ./cmd/plume

run:
	CGO_ENABLED=0 go run -ldflags "$(BASE_LDFLAGS)" ./cmd/plume

test:
	CGO_ENABLED=0 go test -v ./internal/... ./cmd/...

# 在真实系统 WebView 中运行端到端测试。
test-e2e:
	PLUME_WEBVIEW_E2E=1 CGO_ENABLED=0 go test -tags e2e -count=1 -v -run TestRealWKWebView ./internal/ui

vet:
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet ./internal/... ./cmd/...
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go vet ./internal/... ./cmd/...
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/... ./cmd/...
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet -tags e2e ./internal/... ./cmd/...
	CGO_ENABLED=0 go tool mygo vet .

# 完整校验入口：依次执行静态检查、单元测试与真机 WebView 端到端测试。
check: vet test test-e2e

# 刷新 docs/screenshots/ 下的脱敏演示预览截图。
screenshots:
	PLUME_GEN_SHOTS=1 CGO_ENABLED=0 go test -run TestGenerateDemoScreenshots ./internal/ui

# 使用 MyGo 构建本机当前架构应用（跳过 DMG、安装包与公证，便于本地快速验证）。
build-local:
	CGO_ENABLED=0 MYGO_LDFLAGS="$(BASE_LDFLAGS)" go tool mygo build -skip-dmg -skip-installer -skip-notarize

# 使用 MyGo 构建 macOS 双架构（Apple Silicon + Intel）正式包与签名更新产物。
build-macos app:
	CGO_ENABLED=0 MYGO_LDFLAGS="$(BASE_LDFLAGS)" go tool mygo build -platform darwin/arm64,darwin/amd64 -skip-notarize

# 使用 MyGo 零 CGO 交叉编译 Windows amd64 正式包与签名更新产物。
build-win win:
	CGO_ENABLED=0 MYGO_LDFLAGS="$(BASE_LDFLAGS)" go tool mygo build -platform windows/amd64

# 本地一键构建全平台（macOS arm64/amd64 + Windows amd64）产物。
release-local:
	CGO_ENABLED=0 MYGO_LDFLAGS="$(BASE_LDFLAGS)" go tool mygo build -platform darwin/arm64,darwin/amd64,windows/amd64 -skip-notarize

# 重新从矢量 SVG 渲染浅色/深色应用图标与展示图。
icons:
	rsvg-convert -w 1024 -h 1024 resources/icon-light.svg -o resources/icon.png
	cp resources/icon.png resources/icon-light.png
	rsvg-convert -w 1024 -h 1024 resources/icon-dark.svg -o resources/icon-dark.png
	rsvg-convert -w 512 -h 512 resources/icon-light.svg -o internal/ui/assets/icon-light.png
	rsvg-convert -w 512 -h 512 resources/icon-dark.svg -o internal/ui/assets/icon-dark.png

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
