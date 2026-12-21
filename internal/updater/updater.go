package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/version"
)

// CheckResult 表示 GitHub Release 版本检测结果。
type CheckResult struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	ReleaseURL     string `json:"releaseUrl"`
	ReleaseNotes   string `json:"releaseNotes,omitempty"`
	AssetName      string `json:"assetName,omitempty"`
	AssetURL       string `json:"assetUrl,omitempty"`
	PublishedAt    string `json:"publishedAt,omitempty"`
}

// APIBaseURL 为 GitHub API 基础地址，测试时可替换。
var APIBaseURL = "https://api.github.com"

const (
	userAgent    = "plume-mail"
	githubAccept = "application/vnd.github+json"
	checkTimeout = 15 * time.Second
)

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	HTMLURL     string        `json:"html_url"`
	Body        string        `json:"body"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// Check 查询 GitHub 最新 Release（优先系统/环境代理，失败自动回退直连）。
func Check(ctx context.Context, repo string, currentVersion string) (*CheckResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" {
		repo = strings.Trim(strings.TrimSpace(version.GithubRepo), "/")
	}
	if repo == "" {
		return nil, fmt.Errorf("未配置 GitHub 仓库地址")
	}

	currentVersion = strings.TrimSpace(currentVersion)
	if currentVersion == "" {
		currentVersion = version.Version
	}

	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(APIBaseURL, "/"), repo)
	headers := map[string]string{
		"User-Agent": userAgent,
		"Accept":     githubAccept,
	}

	resp, closeIdle, err := doGetWithFallback(ctx, endpoint, headers, checkTimeout)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub 更新接口失败: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
		closeIdle()
	}()

	if resp.StatusCode == http.StatusNotFound {
		return &CheckResult{
			CurrentVersion: currentVersion,
			LatestVersion:  "",
			HasUpdate:      false,
			ReleaseURL:     fmt.Sprintf("https://github.com/%s/releases", repo),
		}, nil
	}

	if resp.StatusCode != http.StatusOK {
		bodySnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(bodySnippet))
		if msg != "" {
			return nil, fmt.Errorf("GitHub 更新接口返回异常状态码 %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("GitHub 更新接口返回异常状态码 %d", resp.StatusCode)
	}

	var release githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, fmt.Errorf("解析 GitHub Release 响应失败: %w", err)
	}

	result := &CheckResult{
		CurrentVersion: currentVersion,
		LatestVersion:  strings.TrimSpace(release.TagName),
		HasUpdate:      CompareVersions(release.TagName, currentVersion) > 0,
		ReleaseURL:     strings.TrimSpace(release.HTMLURL),
		ReleaseNotes:   release.Body,
		PublishedAt:    strings.TrimSpace(release.PublishedAt),
	}
	if result.ReleaseURL == "" {
		result.ReleaseURL = fmt.Sprintf("https://github.com/%s/releases", repo)
	}

	if asset, ok := selectAsset(release.Assets, runtime.GOOS, runtime.GOARCH); ok {
		result.AssetName = asset.Name
		result.AssetURL = asset.BrowserDownloadURL
	}

	return result, nil
}

// CompareVersions 按 SemVer 规则比较两个版本号：-1 表示 a < b，0 表示相等，1 表示 a > b。
func CompareVersions(a, b string) int {
	va := parseSemver(a)
	vb := parseSemver(b)

	maxLen := max(len(va.core), len(vb.core))
	for i := 0; i < maxLen; i++ {
		var na, nb int
		if i < len(va.core) {
			na = va.core[i]
		}
		if i < len(vb.core) {
			nb = vb.core[i]
		}
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
	}

	switch {
	case va.prerelease == "" && vb.prerelease == "":
		return 0
	case va.prerelease == "":
		return 1
	case vb.prerelease == "":
		return -1
	}

	pa := strings.Split(va.prerelease, ".")
	pb := strings.Split(vb.prerelease, ".")
	minLen := min(len(pa), len(pb))
	for i := 0; i < minLen; i++ {
		if cmp := comparePrereleaseIdent(pa[i], pb[i]); cmp != 0 {
			return cmp
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	if len(pa) > len(pb) {
		return 1
	}
	return 0
}

type semverParts struct {
	core       []int
	prerelease string
}

func parseSemver(raw string) semverParts {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	coreStr := s
	prerelease := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		coreStr = s[:idx]
		prerelease = s[idx+1:]
	}
	rawParts := strings.Split(coreStr, ".")
	core := make([]int, 0, len(rawParts))
	for _, part := range rawParts {
		part = strings.TrimSpace(part)
		if part == "" {
			core = append(core, 0)
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			core = append(core, leadingDigits(part))
			continue
		}
		core = append(core, n)
	}
	return semverParts{core: core, prerelease: prerelease}
}

func leadingDigits(s string) int {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}

func comparePrereleaseIdent(a, b string) int {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	isNumA := errA == nil && isAllDigits(a)
	isNumB := errB == nil && isAllDigits(b)

	switch {
	case isNumA && isNumB:
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
		return 0
	case isNumA && !isNumB:
		return -1
	case !isNumA && isNumB:
		return 1
	default:
		if a < b {
			return -1
		}
		if a > b {
			return 1
		}
		return 0
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func selectAsset(assets []githubAsset, goos, goarch string) (githubAsset, bool) {
	var best githubAsset
	bestScore := 0
	for _, asset := range assets {
		if strings.TrimSpace(asset.BrowserDownloadURL) == "" {
			continue
		}
		score := scoreAsset(asset.Name, goos, goarch)
		if score > bestScore {
			bestScore = score
			best = asset
		}
	}
	if bestScore == 0 {
		return githubAsset{}, false
	}
	return best, true
}

func scoreAsset(name, goos, goarch string) int {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" || isAuxAsset(lower) {
		return 0
	}
	tokens := tokenizeAssetName(lower)
	if !matchesOS(lower, tokens, goos) {
		return 0
	}
	score := 0
	switch {
	case matchesArch(lower, tokens, goarch):
		score += 100
	case goos == "darwin" && hasAnyToken(tokens, "universal"):
		score += 60
	case hasAnyKnownArch(lower, tokens):
		return 0
	default:
		score += 20
	}
	switch {
	case strings.HasSuffix(lower, ".dmg"), strings.HasSuffix(lower, ".pkg"):
		score += 24
	case strings.HasSuffix(lower, ".zip"):
		score += 20
	case strings.HasSuffix(lower, ".msi"), (strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "setup")):
		score += 24
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		score += 12
	default:
		score += 1
	}
	return score
}

func isAuxAsset(lowerName string) bool {
	if strings.Contains(lowerName, "checksum") || strings.HasPrefix(lowerName, "update-") {
		return true
	}
	for _, suffix := range []string{".sha256", ".sha512", ".md5", ".sig", ".asc", ".txt", ".json", ".sbom", ".delta"} {
		if strings.HasSuffix(lowerName, suffix) {
			return true
		}
	}
	return false
}

func tokenizeAssetName(lowerName string) map[string]struct{} {
	fields := strings.FieldsFunc(lowerName, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	tokens := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		tokens[f] = struct{}{}
	}
	return tokens
}

func hasAnyToken(tokens map[string]struct{}, candidates ...string) bool {
	for _, c := range candidates {
		if _, ok := tokens[c]; ok {
			return true
		}
	}
	return false
}

func matchesOS(lowerName string, tokens map[string]struct{}, goos string) bool {
	switch goos {
	case "darwin":
		if hasAnyToken(tokens, "windows", "win", "win64", "win32", "linux") {
			return false
		}
		return hasAnyToken(tokens, "darwin", "macos", "osx") || strings.HasSuffix(lowerName, ".dmg") || strings.HasSuffix(lowerName, ".pkg")
	case "windows":
		if hasAnyToken(tokens, "darwin", "macos", "osx", "linux") {
			return false
		}
		return hasAnyToken(tokens, "windows", "win", "win64", "win32") || strings.HasSuffix(lowerName, ".exe") || strings.HasSuffix(lowerName, ".msi")
	default:
		return hasAnyToken(tokens, strings.ToLower(goos))
	}
}

func matchesArch(lowerName string, tokens map[string]struct{}, goarch string) bool {
	switch goarch {
	case "amd64":
		return hasAnyToken(tokens, "amd64", "x64") || strings.Contains(lowerName, "x86_64") || strings.Contains(lowerName, "x86-64")
	case "arm64":
		return hasAnyToken(tokens, "arm64", "aarch64")
	default:
		return hasAnyToken(tokens, strings.ToLower(goarch))
	}
}

func hasAnyKnownArch(lowerName string, tokens map[string]struct{}) bool {
	return hasAnyToken(tokens, "amd64", "x64", "arm64", "aarch64", "386", "i386", "i686", "x86", "armv7", "arm", "riscv64") ||
		strings.Contains(lowerName, "x86_64") || strings.Contains(lowerName, "x86-64")
}

func doGetWithFallback(ctx context.Context, rawURL string, headers map[string]string, headerTimeout time.Duration) (*http.Response, func(), error) {
	transports := buildTransports(rawURL, headerTimeout)
	var lastErr error
	for i, tr := range transports {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			for _, rem := range transports[i:] {
				rem.CloseIdleConnections()
			}
			return nil, nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		client := &http.Client{Transport: tr}
		resp, err := client.Do(req)
		if err != nil {
			tr.CloseIdleConnections()
			lastErr = err
			continue
		}
		for _, unused := range transports[i+1:] {
			unused.CloseIdleConnections()
		}
		activeTr := tr
		return resp, activeTr.CloseIdleConnections, nil
	}
	return nil, nil, lastErr
}

func buildTransports(rawURL string, headerTimeout time.Duration) []*http.Transport {
	if isLoopbackURL(rawURL) {
		return []*http.Transport{cloneTransport(nil, headerTimeout)}
	}
	cfg := netcfg.Get()
	switch cfg.Mode {
	case netcfg.ModeDirect:
		return []*http.Transport{cloneTransport(nil, headerTimeout)}
	case netcfg.ModeCustom:
		return []*http.Transport{netcfg.HTTPTransportFor(cfg, headerTimeout)}
	default:
		sysTr := netcfg.HTTPTransportFor(cfg, headerTimeout)
		return []*http.Transport{sysTr, cloneTransport(nil, headerTimeout)}
	}
}

func cloneTransport(proxyFn func(*http.Request) (*url.URL, error), headerTimeout time.Duration) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = proxyFn
	tr.DialContext = (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.ResponseHeaderTimeout = headerTimeout
	return tr
}

func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
