package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/updater"
	"github.com/KevinXC5/plume/internal/version"
)

const (
	updateProgressThrottle = 50 * time.Millisecond
	updateIdleTimeout      = time.Minute
	updateInitialDelay     = 1500 * time.Millisecond
	updateRetryDelay       = 30 * time.Second
	updateCheckInterval    = 5 * time.Minute
	updateAutoRestartDelay = 5 * time.Second

	autoRestartStateNone      = ""
	autoRestartStateScheduled = "scheduled"
	autoRestartStateDeferred  = "deferred"

	// UpdatePolicyAutoRestart 启动与每 5 分钟自动检测并静默下载，就绪后自动重启应用。
	UpdatePolicyAutoRestart = "auto_restart"
	// UpdatePolicyAutoDownload 启动与每 5 分钟自动检测并静默下载更新（默认）。
	UpdatePolicyAutoDownload = "auto_download"
	// UpdatePolicyCheckOnly 启动与每 5 分钟仅自动检测更新，不自动下载。
	UpdatePolicyCheckOnly = "check_only"
	// UpdatePolicyManual 关闭后台自动检测，仅手动触发。
	UpdatePolicyManual = "manual"
)

func normalizeUpdatePolicy(raw string) string {
	switch strings.TrimSpace(raw) {
	case UpdatePolicyAutoRestart:
		return UpdatePolicyAutoRestart
	case UpdatePolicyCheckOnly:
		return UpdatePolicyCheckOnly
	case UpdatePolicyManual:
		return UpdatePolicyManual
	default:
		return UpdatePolicyAutoDownload
	}
}

var updaterEnabledProbe = func() bool { return mygo.Updater.Enabled() }

// UpdateStatus 描述应用内 MyGo 签名增量更新状态快照。
type UpdateStatus struct {
	Version          string
	Enabled          bool
	Available        string
	InstalledVersion string
	Notes            string
	Installed        bool
	CanReinstall     bool
}

func (s UpdateStatus) HasSupersedingUpdate() bool {
	return s.Installed && s.Available != "" && s.InstalledVersion != "" &&
		updater.CompareVersions(s.Available, s.InstalledVersion) > 0
}

type updateCanceledError struct{}

func (updateCanceledError) Error() string { return "更新已取消，可稍后重试" }
func (updateCanceledError) Unwrap() error { return context.Canceled }

// UpdateManager 将检查、Ed25519 签名验证与 bsdiff 增量安装委托给 mygo.Updater。
type UpdateManager struct {
	mu               sync.Mutex
	pending          *mygo.Update
	busy             bool
	installed        bool
	installedVersion string
	cancelInstall    context.CancelFunc

	enabledOnce   sync.Once
	enabledCached bool

	restartFn     func()
	policyFn      func() string
	foundFn       func(UpdateStatus)
	availableFn   func(UpdateStatus)
	readyFn       func(UpdateStatus)
	installFailFn func()
	progressFn    func(downloaded, total int64)
}

func newUpdateManager(restartFn func()) *UpdateManager {
	if raw := strings.TrimSpace(os.Getenv("PLUME_UPDATE_URL")); raw != "" {
		if src, err := newDirUpdateSource(raw, runtime.GOOS, runtime.GOARCH); err == nil {
			mygo.Updater.SetSource(src)
			log.Printf("[updater] 已启用自定义更新源: %s", raw)
		}
	} else if repo := strings.Trim(strings.TrimSpace(version.GithubRepo), "/"); repo != "" {
		mygo.Updater.SetSource(newGitHubFallbackUpdateSource(repo, runtime.GOOS, runtime.GOARCH))
	}
	return &UpdateManager{restartFn: restartFn}
}

type updateRoute struct {
	name      string
	transport *http.Transport
}

func buildUpdateRoutes(targetURL string, headerTimeout time.Duration) []updateRoute {
	if isLoopbackURL(targetURL) {
		return []updateRoute{{name: "direct", transport: newUpdateTransport(nil, headerTimeout)}}
	}
	cfg := netcfg.Get()
	switch cfg.Mode {
	case netcfg.ModeDirect:
		return []updateRoute{{name: "direct", transport: newUpdateTransport(nil, headerTimeout)}}
	case netcfg.ModeCustom:
		return []updateRoute{{name: "custom-proxy", transport: netcfg.HTTPTransportFor(cfg, headerTimeout)}}
	default:
		sysTr := netcfg.HTTPTransportFor(cfg, headerTimeout)
		return []updateRoute{
			{name: "system-proxy", transport: sysTr},
			{name: "direct", transport: newUpdateTransport(nil, headerTimeout)},
		}
	}
}

func newUpdateTransport(proxyFn func(*http.Request) (*url.URL, error), headerTimeout time.Duration) *http.Transport {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = proxyFn
	base.DialContext = (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	base.TLSHandshakeTimeout = 10 * time.Second
	base.ResponseHeaderTimeout = headerTimeout
	return base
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

// checkUpdateRedirect 校验更新下载跳转链，严禁从 HTTPS 降级至明文 HTTP 或跳转非法协议。
func checkUpdateRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("更新下载重定向次数过多")
	}
	target := req.URL.String()
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "https" && !(scheme == "http" && isLoopbackURL(target)) {
		return fmt.Errorf("拒绝更新下载跳转至非安全协议: %q", target)
	}
	if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && scheme != "https" {
		return fmt.Errorf("拒绝将 HTTPS 更新下载降级重定向至 HTTP: %q", target)
	}
	return nil
}

func openURLWithFallback(ctx context.Context, targetURL string, headerTimeout time.Duration) (io.ReadCloser, error) {
	u, err := url.Parse(targetURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("无效的更新下载地址: %q", targetURL)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackURL(targetURL)) {
		return nil, fmt.Errorf("更新地址仅允许 https 或本机回环 http: %q", targetURL)
	}
	var lastErr error
	for _, rt := range buildUpdateRoutes(targetURL, headerTimeout) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "mygo-updater")
		client := &http.Client{
			Transport:     rt.transport,
			CheckRedirect: checkUpdateRedirect,
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("[%s] %w", rt.name, err)
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return resp.Body, nil
		}
		resp.Body.Close()
		lastErr = fmt.Errorf("[%s] GET %s: %s", rt.name, targetURL, resp.Status)
		if resp.StatusCode == http.StatusNotFound {
			return nil, lastErr
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("无法下载更新资源: %s", targetURL)
}

type githubFallbackUpdateSource struct{ manifestURL string }

func newGitHubFallbackUpdateSource(repo, goos, goarch string) *githubFallbackUpdateSource {
	name := "update-" + goos + "-" + goarch + ".json"
	return &githubFallbackUpdateSource{
		manifestURL: "https://github.com/" + strings.Trim(repo, "/") + "/releases/latest/download/" + name,
	}
}

func (s *githubFallbackUpdateSource) Manifest(ctx context.Context, _ bool) (io.ReadCloser, error) {
	return openURLWithFallback(ctx, s.manifestURL, 12*time.Second)
}

func (s *githubFallbackUpdateSource) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	return openURLWithFallback(ctx, rawURL, 30*time.Second)
}

type dirUpdateSource struct {
	baseURL string
	target  string
}

func newDirUpdateSource(rawURL, goos, goarch string) (*dirUpdateSource, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("无效更新源: %q", rawURL)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackURL(rawURL)) {
		return nil, fmt.Errorf("更新源仅允许 https 或本机回环 http")
	}
	return &dirUpdateSource{
		baseURL: strings.TrimRight(u.String(), "/"),
		target:  goos + "-" + goarch,
	}, nil
}

func (s *dirUpdateSource) Manifest(ctx context.Context, _ bool) (io.ReadCloser, error) {
	return openURLWithFallback(ctx, s.baseURL+"/update-"+s.target+".json", 12*time.Second)
}

func (s *dirUpdateSource) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	targetURL := rawURL
	if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
		if idx := strings.LastIndex(u.Path, "/"); idx >= 0 && idx+1 < len(u.Path) {
			targetURL = s.baseURL + "/" + u.Path[idx+1:]
		}
	}
	return openURLWithFallback(ctx, targetURL, 30*time.Second)
}

func (u *UpdateManager) enabled() bool {
	u.enabledOnce.Do(func() {
		u.enabledCached = updaterEnabledProbe()
	})
	return u.enabledCached
}

func (u *UpdateManager) version() string {
	if v := strings.TrimSpace(mygo.App.Version()); v != "" && v != "0.0.0" {
		return v
	}
	return version.Version
}

func (u *UpdateManager) Status() UpdateStatus {
	enabled := u.enabled()
	u.mu.Lock()
	defer u.mu.Unlock()
	st := UpdateStatus{
		Version:          u.version(),
		Enabled:          enabled,
		Installed:        u.installed,
		InstalledVersion: u.installedVersion,
		CanReinstall:     runtime.GOOS == "darwin",
	}
	if u.pending != nil {
		st.Available = u.pending.Version
		st.Notes = releaseNotesSince(u.pending.Notes, st.Version)
	} else if u.installed && u.installedVersion != "" {
		st.Available = u.installedVersion
	}
	return st
}

func (u *UpdateManager) Check(ctx context.Context) (UpdateStatus, error) {
	if !u.enabled() {
		return UpdateStatus{}, mygo.ErrUpdatesDisabled
	}
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return UpdateStatus{}, errors.New("正在检查或安装更新，请稍后再试")
	}
	u.busy = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	up, err := mygo.Updater.Check(ctx)
	if err != nil {
		log.Printf("[updater] 检查更新失败: %v", err)
		return UpdateStatus{}, errors.New("检查更新失败，请检查网络连接后重试")
	}

	u.mu.Lock()
	if u.installed {
		if up != nil && (u.installedVersion == "" || updater.CompareVersions(up.Version, u.installedVersion) > 0) {
			u.pending = up
		}
	} else {
		u.pending = up
	}
	u.mu.Unlock()
	return u.Status(), nil
}

func (u *UpdateManager) Install(ctx context.Context) (UpdateStatus, error) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return UpdateStatus{}, errors.New("正在检查或安装更新，请稍后再试")
	}
	canSupersede := u.installed && runtime.GOOS == "darwin" &&
		u.pending != nil && u.installedVersion != "" &&
		updater.CompareVersions(u.pending.Version, u.installedVersion) > 0
	if u.pending == nil || (u.installed && !canSupersede) {
		u.mu.Unlock()
		return UpdateStatus{}, errors.New("没有需要安装的更新")
	}
	up := u.pending
	u.busy = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	u.mu.Lock()
	u.cancelInstall = cancel
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.cancelInstall = nil
		u.mu.Unlock()
	}()

	if err := u.installWithIdleTimeout(ctx, up, updateIdleTimeout); err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			log.Printf("[updater] 更新安装已取消 (version=%s)", up.Version)
			return UpdateStatus{}, updateCanceledError{}
		case errors.Is(err, context.DeadlineExceeded):
			log.Printf("[updater] 更新下载超时 (version=%s): %v", up.Version, err)
			return UpdateStatus{}, errors.New("更新下载超时，请稍后重试")
		default:
			log.Printf("[updater] 安装更新失败 (version=%s): %v", up.Version, err)
			return UpdateStatus{}, errors.New("安装更新失败，当前版本仍可继续使用")
		}
	}

	u.mu.Lock()
	u.installed = true
	u.installedVersion = up.Version
	u.mu.Unlock()
	return u.Status(), nil
}

func (u *UpdateManager) installWithIdleTimeout(ctx context.Context, up *mygo.Update, idle time.Duration) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var timedOut atomic.Bool
	var mu sync.Mutex
	var downloaded, total int64
	finished := false
	lastProgress := time.Now()
	var timer *time.Timer
	timer = time.AfterFunc(idle, func() {
		mu.Lock()
		defer mu.Unlock()
		if finished {
			return
		}
		if rem := idle - time.Since(lastProgress); rem > 0 {
			timer.Reset(rem)
			return
		}
		timedOut.Store(true)
		cancel()
	})
	defer func() {
		mu.Lock()
		finished = true
		timer.Stop()
		mu.Unlock()
	}()

	emit, _ := newThrottledUpdateProgress(func(n, size int64) {
		if u.progressFn != nil {
			u.progressFn(n, size)
		}
	})

	err := up.Install(ctx, func(n, size int64) {
		mu.Lock()
		if !finished && (n > downloaded || size != total) {
			downloaded, total = n, size
			lastProgress = time.Now()
			if size > 0 && n >= size {
				timer.Stop()
			} else {
				timer.Reset(idle)
			}
		}
		mu.Unlock()
		emit(n, size)
	})
	if err != nil && timedOut.Load() {
		return context.DeadlineExceeded
	}
	return err
}

func (u *UpdateManager) CancelInstall() {
	u.mu.Lock()
	cancel := u.cancelInstall
	u.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (u *UpdateManager) Restart() error {
	u.mu.Lock()
	installed := u.installed
	u.mu.Unlock()
	if !installed {
		return errors.New("请先完成更新安装")
	}
	if u.restartFn == nil {
		return errors.New("当前环境无法自动重启，请关闭应用后重新打开")
	}
	u.restartFn()
	return nil
}

// StartBackground 软件启动时自动检查一次更新，之后每隔 5 分钟自动检查一次；
// 根据用户更新策略决定静默自动下载、仅提示不下载或跳过检查。
func (u *UpdateManager) StartBackground(stopCh <-chan struct{}) {
	if !u.enabled() {
		return
	}
	go func() {
		timer := time.NewTimer(updateInitialDelay)
		defer timer.Stop()
		retriedEarly := false
		for {
			select {
			case <-stopCh:
				return
			case <-timer.C:
				failed := u.runAutoCheckCycle(stopCh)
				if failed && !retriedEarly {
					retriedEarly = true
					timer.Reset(updateRetryDelay)
					continue
				}
				retriedEarly = true
				timer.Reset(updateCheckInterval)
			}
		}
	}()
}

func (u *UpdateManager) currentPolicy() string {
	if u.policyFn == nil {
		return UpdatePolicyAutoDownload
	}
	return normalizeUpdatePolicy(u.policyFn())
}

func (u *UpdateManager) runAutoCheckCycle(stopCh <-chan struct{}) bool {
	policy := u.currentPolicy()
	if policy == UpdatePolicyManual {
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	status, err := u.Check(ctx)
	if err != nil {
		return true
	}
	if status.Available == "" || (status.Installed && !status.HasSupersedingUpdate()) {
		// 若已有已安装就绪的更新且当前为自动重启策略，交由上层按是否延后/跳过决定是否补触发自动重启。
		if status.Installed && policy == UpdatePolicyAutoRestart && u.readyFn != nil {
			u.readyFn(status)
		}
		return false
	}

	// 仅检测不下载模式：更新界面状态与红点提示，等待用户手动点击下载。
	if policy == UpdatePolicyCheckOnly {
		if u.foundFn != nil {
			u.foundFn(status)
		}
		return false
	}

	// 自动下载 / 自动更新并重启模式：发现新版本后自动静默下载，就绪后由 readyFn 通知界面或安排自动重启。
	if u.availableFn != nil {
		u.availableFn(status)
	}
	installedStatus, err := u.Install(ctx)
	if err != nil || !installedStatus.Installed {
		if u.installFailFn != nil {
			u.installFailFn()
		}
		return true
	}
	if u.readyFn != nil {
		u.readyFn(installedStatus)
	}
	return false
}

func newThrottledUpdateProgress(emit func(downloaded, total int64)) (func(downloaded, total int64), func()) {
	var (
		mu             sync.Mutex
		hasProgress    bool
		lastEmit       time.Time
		lastDownloaded int64
		lastTotal      int64
	)
	reset := func() {
		mu.Lock()
		hasProgress = false
		lastEmit = time.Time{}
		lastDownloaded = 0
		lastTotal = 0
		mu.Unlock()
	}
	fn := func(downloaded, total int64) {
		now := time.Now()
		mu.Lock()
		complete := total > 0 && downloaded >= total
		lastComplete := hasProgress && lastTotal > 0 && lastDownloaded >= lastTotal
		stateChanged := !hasProgress || downloaded < lastDownloaded || (downloaded > 0) != (lastDownloaded > 0) || (total > 0) != (lastTotal > 0) || (complete && !lastComplete)
		shouldEmit := stateChanged || now.Sub(lastEmit) >= updateProgressThrottle
		if shouldEmit {
			hasProgress = true
			lastEmit = now
			lastDownloaded = downloaded
			lastTotal = total
		}
		mu.Unlock()
		if shouldEmit {
			emit(downloaded, total)
		}
	}
	return fn, reset
}

func parseThreePartVersion(s string) (v [3]int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(s), "v"), ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func releaseNotesSince(notes, current string) string {
	type section struct {
		version [3]int
		lines   []string
	}
	var sections []section
	for _, line := range strings.Split(strings.ReplaceAll(notes, "\r\n", "\n"), "\n") {
		if rest, found := strings.CutPrefix(line, "### "); found {
			if v, ok := parseThreePartVersion(rest); ok {
				sections = append(sections, section{version: v})
			}
		}
		if len(sections) == 0 {
			if strings.TrimSpace(line) != "" {
				return notes
			}
			continue
		}
		last := &sections[len(sections)-1]
		last.lines = append(last.lines, line)
	}
	if len(sections) == 0 {
		return notes
	}
	kept := sections
	if base, ok := parseThreePartVersion(current); ok {
		kept = nil
		for _, s := range sections {
			if slices.Compare(s.version[:], base[:]) > 0 {
				kept = append(kept, s)
			}
		}
		if len(kept) == 0 {
			kept = sections[:1]
		}
	}
	if len(kept) == 1 {
		return strings.TrimSpace(strings.Join(kept[0].lines[1:], "\n"))
	}
	var b strings.Builder
	for _, s := range kept {
		b.WriteString(strings.TrimSpace(strings.Join(s.lines, "\n")))
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}
