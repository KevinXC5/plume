package ui

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/KevinXC5/plume/internal/ai"
	"github.com/KevinXC5/plume/internal/applog"
	"github.com/KevinXC5/plume/internal/control"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
	"github.com/KevinXC5/plume/internal/updater"
	"github.com/KevinXC5/plume/internal/version"
)

// QuickViewID 定义左侧全局快捷视图标识。
type QuickViewID string

const (
	ViewAllInbox  QuickViewID = "all-inbox"
	ViewAllUnread QuickViewID = "all-unread"
	ViewFlagged   QuickViewID = "flagged"
	ViewSnoozed   QuickViewID = "snoozed"
	ViewSent      QuickViewID = "sent"
	ViewDrafts    QuickViewID = "drafts"
	ViewArchive   QuickViewID = "archive"
	ViewTrash     QuickViewID = "trash"
)

// NavScope 严格区分「顶部全局快捷视图」与「具体某个邮箱下的文件夹」，两者互不误联动。
type NavScope int

const (
	ScopeQuick NavScope = iota
	ScopeAccountFolder
)

type toastEvent struct {
	seq   int
	toast *myui.Toast
}

// bgRuntimeSnapshot 供后台 goroutine（自动同步循环、新邮件通知回调、WebView 渲染）无锁读取的不可变快照，
// 仅在 UI 主线程修改对应信号时原子替换，彻底消除后台直接调用 Signal.Peek() 的数据竞争。
type bgRuntimeSnapshot struct {
	AutoSyncMinutes    int
	Syncing            bool
	SyncLimit          int
	NotifyEnabled      bool
	NotifySystem       bool
	NotifyInAppPopup   bool
	NotifySysSupported bool
	NotifyPreview      bool
	NotifySound        bool
	IsSmartisan        bool
	IsDemoMode         bool
	UpdatePolicy       string
}

// MailModel 为 Plume 客户端完整响应式状态中心（单次挂载 + 细粒度信号驱动）。
type MailModel struct {
	engine               *mail.Engine
	updater              *UpdateManager
	win                  *mygo.Window
	dispatchFn           func(func()) // 测试钩子：可替换 UI 线程派发以复现真实异步调度时序
	htmlView             *myui.Signal[*mygo.WebView]
	composeEditorView    *myui.Signal[*mygo.WebView]
	composeQuoteView     *myui.Signal[*mygo.WebView]
	htmlViewCapable      bool
	composeEditorCapable bool
	composeQuoteCapable  bool
	demoLocked           bool // 显式 --demo 启动时锁定演示隔离态，禁止任何后台回调混入真实账号数据
	bgSnap               atomic.Pointer[bgRuntimeSnapshot]
	reloadGen            atomic.Uint64
	lastAppliedReloadGen uint64
	lastEngineVersion    uint64
	aiOpMu               sync.Mutex
	aiModelsSeq          uint64
	aiModelsCancel       context.CancelFunc
	aiTestSeq            uint64
	aiTestCancel         context.CancelFunc
	aiSummarySeq         uint64
	aiSummaryCancel      context.CancelFunc
	aiCfgMu              sync.Mutex
	savedAIProvider      string
	savedAIBaseURL       string
	savedAIModel         string
	aiProviderConfigs    map[string]store.AIProviderConfig
	aiFetchedModels      map[string][]string
	composeSessionID     uint64
	stopCh               chan struct{}

	// 核心数据信号
	accounts        *myui.Signal[[]mail.AccountConfig]
	foldersByAcct   *myui.Signal[map[string][]mail.Folder]
	messages        *myui.Signal[[]mail.Message]
	isDemoMode      *myui.Signal[bool]
	activeScope     *myui.Signal[NavScope]
	activeView      *myui.Signal[QuickViewID]
	activeAccountID *myui.Signal[string] // "" 表示全部账号
	activeFolderID  *myui.Signal[string] // ScopeAccountFolder 时表示具体某账号的远端文件夹 ID
	activeFolderTxt *myui.Signal[string]
	searchQuery       *myui.Signal[string]
	searchField       *myui.Signal[mail.SearchField]
	localSearchQuery     *myui.Signal[string]
	localSearchField     *myui.Signal[mail.SearchField]
	localSearchHits      *myui.Signal[map[string]bool]
	localSearchExcerpts  *myui.Signal[map[string]string]
	remoteSearchBusy     *myui.Signal[bool]
	remoteSearchQuery    *myui.Signal[string]
	remoteSearchField    *myui.Signal[mail.SearchField]
	remoteSearchHits     *myui.Signal[map[string]bool]
	remoteSearchExcerpts *myui.Signal[map[string]string]
	selectedID        *myui.Signal[string]
	activeReaderID    *myui.Signal[string]
	selectedIDs       *myui.Signal[map[string]bool]
	multiSelectMode   *myui.Signal[bool]
	selectionAnchorID string
	readerScroll     *myui.ScrollState
	listScrollReq    *myui.Signal[listScrollRequest]
	folderLoadingMore *myui.Signal[bool]
	folderHasMore     *myui.Signal[bool]
	folderLoadedCount *myui.Signal[int]
	folderTotalCount  *myui.Signal[int]

	// 过滤与排序
	filterOnlyUnread *myui.Signal[bool]
	filterOnlyAttach *myui.Signal[bool]
	filterOnlyStar   *myui.Signal[bool]
	unreadStickyIDs  *myui.Signal[map[string]bool] // 「所有未读」或「仅看未读」会话内点开标已读的邮件滞留保护，避免刚点开就消失
	sortMode         *myui.Signal[string]          // "newest" | "oldest" | "unread"

	// 同步状态（有界事件触发，无任何轮询空转）
	syncing             *myui.Signal[bool]
	syncStatus          *myui.Signal[string]
	syncOpCount         atomic.Int32
	syncScopeMu         sync.Mutex
	syncFolderCounts    map[string]int
	syncRoleCounts      map[mail.FolderRole]int
	syncGlobalInbox     int
	syncingFolders      *myui.Signal[map[string]bool]
	syncingRoles        *myui.Signal[map[mail.FolderRole]bool]
	syncingGlobalInbox  *myui.Signal[bool]
	activeFolderSyncing *myui.Memo[bool]
	refreshing          atomic.Bool
	presyncing          atomic.Bool
	refreshAngle        *myui.Signal[float32]

	// 当前文件夹全量同步状态（支持实时进度展示、点击取消与不同视图隔离）
	fullSyncActive          *myui.Signal[bool]
	fullSyncScopeKey        *myui.Signal[string]
	fullSyncSynced          *myui.Signal[int]
	fullSyncTotal           *myui.Signal[int]
	activeFolderFullSyncing *myui.Memo[bool]
	fullSyncMu              sync.Mutex
	fullSyncCancel          context.CancelFunc
	fullSyncSeq             uint64

	// 三栏宽度与侧栏账号展开映射
	sidebarCollapsed *myui.Signal[bool]
	sidebarWidth     *myui.Signal[float32]
	listWidth        *myui.Signal[float32]
	expandedAcct *myui.Signal[map[string]bool]

	// 外观、阅读与邮箱偏好（themeMode: "system" | "light" | "dark"，uiStyle: "smartisan" | "classic"）
	themeMode           *myui.Signal[string]
	uiStyle             *myui.Signal[string]
	darkMode            *myui.Signal[bool]
	listDensity         *myui.Signal[string] // "comfortable" | "compact"
	showListAvatars       *myui.Signal[bool]
	listServiceIcons      *myui.Signal[bool]
	hideDockIcon          *myui.Signal[bool]
	onHideDockIconChanged func(bool)
	autoSyncMinutes     *myui.Signal[int]    // 0 / 1 / 3 / 5 / 15
	syncLimit           *myui.Signal[int]    // 30 / 50 / 100 / 200（默认 50）
	groupByThread       *myui.Signal[bool]
	markReadOnOpen      *myui.Signal[bool]
	blockRemoteImages   *myui.Signal[bool]
	includeQuoteOnReply *myui.Signal[bool]
	confirmBeforeSend   *myui.Signal[bool]
	confirmSendPending  *myui.Signal[bool]
	signatureEnabled    *myui.Signal[bool]
	signatureText       *myui.Signal[string]
	sigEditAccountID    *myui.Signal[string]
	accountSignatures   *myui.Signal[map[string]store.AccountSignature]
	aiSummaryOpen       *myui.Signal[bool]
	metaExpanded        *myui.Signal[bool]
	preferPlainText     *myui.Signal[bool]
	htmlBodyHeight      *myui.Signal[float32]
	composeEditorHeight *myui.Signal[float32]
	composeQuoteHeight  *myui.Signal[float32]
	aggregatedSenders   *myui.Signal[map[string]bool]

	// AI 助手配置与摘要缓存
	aiSettingsSubTab  *myui.Signal[string] // "provider" | "general" | "cli"
	aiProvider        *myui.Signal[string]
	aiBaseURL         *myui.Signal[string]
	aiModel           *myui.Signal[string]
	aiAPIKeyInput       *myui.Signal[string] // 表单临时输入，不回显旧 key
	aiShowAPIKey        *myui.Signal[bool]
	aiKeyConfigured     *myui.Signal[bool]
	aiKeyRevealedOrigin string // 点击眼睛回填密钥时对应的来源标识，防止修改 Base URL 后跨来源泄露
	aiKeyRevealedValue  string
	aiLanguage        *myui.Signal[string] // "auto" | "zh" | "en"
	aiStyle           *myui.Signal[string] // "concise" | "detailed" | "action"
	aiAutoSummary     *myui.Signal[bool]
	aiCustomPrompt    *myui.Signal[string]
	aiAvailableModels *myui.Signal[[]string]
	aiModelsLoading   *myui.Signal[bool]
	aiModelsErr       *myui.Signal[string]
	aiModelFilter     *myui.Signal[string]
	aiTesting         *myui.Signal[bool]
	aiTestMsg         *myui.Signal[string]
	aiTestErr         *myui.Signal[string]
	aiSummaries       *myui.Signal[map[string]ai.SummaryResult]
	aiSummaryOrder    []string
	aiSummaryLoading  *myui.Signal[bool]
	aiSummaryErr      *myui.Signal[string]

	// 本地 CLI（AI 自动化整理邮件）控制服务与软链管理状态（默认关闭）
	cliAccessMode *myui.Signal[string] // "off" | "readonly" | "organize"
	cliLinkPath   *myui.Signal[string]
	cliListenAddr *myui.Signal[string]
	cliStatusText *myui.Signal[string]
	cliStatusErr  *myui.Signal[string]
	cliMu         sync.Mutex
	cliSrv        *control.Server
	cliHooks      *cliRuntimeHooks

	// Arc UI 邮件列表右键菜单与丝滑交互动效状态
	contextMenu          *myui.Signal[MailContextMenuState]
	sidebarMenu          *myui.Signal[SidebarContextMenuState]
	folderDialogOpen     *myui.Signal[bool]
	folderDialogMode     *myui.Signal[string] // "create" | "rename" | "delete"
	folderDialogAcctID   *myui.Signal[string]
	folderDialogFolderID *myui.Signal[string]
	folderDialogOldName  *myui.Signal[string]
	folderDialogName     *myui.Signal[string]
	folderDialogErr      *myui.Signal[string]
	folderDialogBusy     *myui.Signal[bool]
	folderDialogCallback func(mail.Folder)

	autoRules           *myui.Signal[[]mail.AutoMoveRule]
	folderOrders        *myui.Signal[map[string][]string]
	rulesFilterAcctID   *myui.Signal[string]
	ruleRunningID       *myui.Signal[string]
	ruleDialogOpen      *myui.Signal[bool]
	ruleDialogAcctID    *myui.Signal[string]
	ruleDialogMatchType *myui.Signal[mail.AutoMoveRuleType]
	ruleDialogValue     *myui.Signal[string]
	ruleDialogDisplay   *myui.Signal[string]
	ruleDialogTargetID  *myui.Signal[string]
	ruleDialogApplyNow  *myui.Signal[bool]
	ruleDialogErr       *myui.Signal[string]
	ruleDialogBusy      *myui.Signal[bool]
	hoveredMessageID     *myui.Signal[string]
	toolbarHoveredID     *myui.Signal[string]
	toolbarConfirmID     *myui.Signal[string]
	listToolbarHoveredID *myui.Signal[string]
	listToolbarConfirmID *myui.Signal[string]
	sidebarConfirmID     *myui.Signal[string]
	otpCopiedKey         *myui.Signal[string]
	unsubscribeStates    *myui.Signal[map[string]unsubscribeUIState]

	// Arc UI 动态过程胶囊按钮状态机（Idle / Pending / Success / Error）
	composeSendState  *myui.Signal[ActionBtnState]
	composeDraftState *myui.Signal[ActionBtnState]
	aiModelsState     *myui.Signal[ActionBtnState]
	aiTestState       *myui.Signal[ActionBtnState]
	aiSaveState       *myui.Signal[ActionBtnState]
	aiPromptSaveState *myui.Signal[ActionBtnState]
	imapTestState     *myui.Signal[ActionBtnState]
	imapSaveState     *myui.Signal[ActionBtnState]
	imapAddState      *myui.Signal[ActionBtnState]
	oauthReauthState  *myui.Signal[ActionBtnState]
	updateCheckState  *myui.Signal[ActionBtnState]
	cleanupTrashState *myui.Signal[ActionBtnState]
	cleanupPermState  *myui.Signal[ActionBtnState]
	sigSaveState      *myui.Signal[ActionBtnState]
	cacheClearState   *myui.Signal[ActionBtnState]
	logClearState     *myui.Signal[ActionBtnState]

	// 邮箱管理表单在途异步操作控制（切换标签 / 切换账号 / 关闭弹窗时立即取消旧请求并重置按钮态）
	imapOpMu     sync.Mutex
	imapOpSeq    uint64
	imapOpCancel context.CancelFunc

	// 存储空间清理中心
	storageStats        *myui.Signal[mail.LocalStorageStats]
	cleanupAccountID    *myui.Signal[string]
	cleanupMode         *myui.Signal[mail.CleanupMode]
	cleanupMinSizeMB    *myui.Signal[int]
	cleanupOlderDays    *myui.Signal[int]
	cleanupSkipStarred  *myui.Signal[bool]
	cleanupSelectedIDs  *myui.Signal[map[string]bool]
	cleanupRunning      *myui.Signal[bool]
	cleanupProgressText *myui.Signal[string]
	cleanupConfirmPerm  *myui.Signal[bool]

	// 弹出菜单
	composeMenuOpen *myui.Signal[bool]
	sortMenuOpen    *myui.Signal[bool]
	filterMenuOpen         *myui.Signal[bool]
	clearFolderMenuOpen    *myui.Signal[bool]
	clearFolderConfirmMode *myui.Signal[string] // "" | "trash" | "permanent"
	clearFolderBusy        *myui.Signal[bool]
	canClearCurrentFolder  *myui.Memo[bool]
	currentFolderIsTrash   *myui.Memo[bool]
	snoozeMenuOpen  *myui.Signal[bool]
	moreMenuOpen    *myui.Signal[bool]

	// 撰写 / 回复 / 转发标准邮件弹窗
	composeOpen                  *myui.Signal[bool]
	composeFromMenuOpen          *myui.Signal[bool]
	composeCcExpanded            *myui.Signal[bool]
	composeContactPickerOpen     *myui.Signal[bool]
	composeContactPickerTarget   *myui.Signal[string] // "to" | "cc"
	composeContactPickerQuery    *myui.Signal[string]
	composeContactPickerSelected *myui.Signal[map[string]bool]
	composeTitle                 *myui.Signal[string] // "新建邮件" | "回复" | "回复全部" | "转发"
	composeFromID       *myui.Signal[string]
	composeTo           *myui.Signal[string]
	composeCc           *myui.Signal[string]
	composeSubject      *myui.Signal[string]
	composeBody           *myui.Signal[string]
	composeBodyHTML       *myui.Signal[string]
	composeMentionContext *myui.Signal[string]
	composeEditorSeq      *myui.Signal[uint64]
	composeQuotedHeader   *myui.Signal[string]
	composeQuotedMeta     *myui.Signal[string]
	composeQuotedBody     *myui.Signal[string]
	composeQuotedHTML     *myui.Signal[string]
	composeIncludeQuote   *myui.Signal[bool]
	composeInReplyTo      *myui.Signal[string]
	composeReferences     *myui.Signal[string]
	composeThreadID       *myui.Signal[string]
	composeSending        *myui.Signal[bool]
	composeClosing        bool // 发信/存草稿成功后的短暂延迟关窗窗口期，严禁重复提交
	composeSigEnabled     *myui.Signal[bool]
	composeSigText        *myui.Signal[string]
	composeAttachments    *myui.Signal[[]mail.OutgoingAttachment]
	composeDraftSource    *mail.Message
	draftAttachmentStatus *myui.Signal[string]
	draftMissing          *myui.Signal[[]draftAttachment]
	draftRetryMu          sync.Mutex
	draftRetryCancel      context.CancelFunc

	// 邮箱账号管理大弹窗（左侧账号列表 + 右侧编辑/新建配置）
	manageAccountsOpen *myui.Signal[bool]
	manageSelectedID   *myui.Signal[string] // "" 表示右侧处于「添加新账号」模式，否则为正在编辑的账号 ID
	addProviderType    *myui.Signal[mail.ProviderType]
	imapEmail          *myui.Signal[string]
	imapPassword       *myui.Signal[string]
	imapDisplayName    *myui.Signal[string]
	imapLabel          *myui.Signal[string]
	imapColorHex       *myui.Signal[string]
	imapIsDefault      *myui.Signal[bool]
	imapHost           *myui.Signal[string]
	imapPort           *myui.Signal[string]
	imapTLS            *myui.Signal[string]
	smtpHost           *myui.Signal[string]
	smtpPort           *myui.Signal[string]
	smtpTLS            *myui.Signal[string]
	imapAdvancedOpen   *myui.Signal[bool]
	imapBusy           *myui.Signal[bool]
	imapTesting        *myui.Signal[bool]
	imapPendingHint    *myui.Signal[string]
	imapError          *myui.Signal[string]
	imapSuccess        *myui.Signal[string]
	oauthClientID      *myui.Signal[string]
	oauthTenantID      *myui.Signal[string]
	oauthGuideOpen     *myui.Signal[bool]
	oauthStatusText    *myui.Signal[string]

	// 设置与关于/在线更新弹窗（左右分栏）
	settingsOpen           *myui.Signal[bool]
	settingsTab            *myui.Signal[string] // "general" | "reading" | "compose" | "ai" | "accounts" | "storage" | "about"
	settingsAccountsMode   *myui.Signal[string] // "" 列表 | "add" 页内添加 | "edit" 页内编辑
	notifyEnabled          *myui.Signal[bool]
	notifySystem           *myui.Signal[bool]
	notifyInAppPopup       *myui.Signal[bool]
	notifyPreview          *myui.Signal[bool]
	notifySound            *myui.Signal[bool]
	notifySysSupported     *myui.Signal[bool]
	notifyTestState        *myui.Signal[ActionBtnState]
	notifyTestMsg          *myui.Signal[string]
	notifyTestErr          *myui.Signal[string]
	proxy                  *proxySettingsState
	updatePolicy            *myui.Signal[string] // "auto_restart" | "auto_download" | "check_only" | "manual"
	updateAutoRestartState  *myui.Signal[string] // "" | "scheduled" | "deferred"
	checkingUpdateSig       *myui.Signal[bool]
	updateNativeEnabledSig  *myui.Signal[bool]
	updateAvailableSig      *myui.Signal[string]
	updateInstalledSig      *myui.Signal[bool]
	updateInstalledVerSig   *myui.Signal[string]
	updateCanReinstallSig   *myui.Signal[bool]
	updateDownloadingSig    *myui.Signal[bool]
	updateDownloadedSig     *myui.Signal[int64]
	updateTotalSig          *myui.Signal[int64]
	updateMaxRatioSig       *myui.Signal[float64]
	updateNotesSig          *myui.Signal[string]
	updateExpandedVers      *myui.Signal[map[string]bool]
	updateErrSig            *myui.Signal[string]
	updateResultSig         *myui.Signal[*updater.CheckResult]
	autoRestartMu           sync.Mutex
	autoRestartTimer        *time.Timer
	autoRestartSeq          uint64
	autoRestartScheduledVer string
	autoRestartDismissedVer string
	autoRestartDelay        time.Duration
	updateMarkdownOpts      markdown.Options
	aiMarkdownOpts         markdown.Options

	// ⌘K 命令面板、Toast 与右上角实时新邮件通知卡片
	palette           *command.State
	toastSig          *myui.Signal[toastEvent]
	newMailPopup      *myui.Signal[*NewMailPopupItem]
	newMailSeq        uint64
	attachContextMenu *myui.Signal[AttachmentContextMenuState]
	savedAttachMu     sync.Mutex
	savedAttachPaths  map[string]string

	// 外部钩子（真机运行时注入）
	onThemeModeChange func(mode string)
	onUIStyleChange   func(style string)
	onThemeChange     func(dark bool)
	onUnreadChange    func(unread int)
	onTrayStateChange    func()
	onClipboardWriteText func(string)
	onUnsubscribeExec    func(ctx context.Context, msg mail.Message, info mail.UnsubscribeInfo) mail.UnsubscribeResult
	onOpenExternalURL    func(rawURL string)
	onLoadHTML                func(html string, dark bool)
	onLoadMessageHTML         func(msg mail.Message, dark bool)
	onReleaseHTMLView         func()
	onLoadComposeQuoteHTML      func(html string, dark bool)
	onReleaseComposeQuoteView   func()
	onOpenComposeEditor         func(initialHTML, initialPlain string, dark, smartisan bool)
	onReleaseComposeEditor      func()
	onSetComposeEditorTheme     func(dark, smartisan bool)
	onExecComposeEditorCmd      func(cmd, value string)
	onApplyComposeEditorMention func(mention string)
	onReadComposeEditorSnapshot func(ctx context.Context) (string, string, bool)
	onAuthorizeMicrosoft        func(ctx context.Context, req mail.MicrosoftAuthRequest) (*mail.MicrosoftAuthResult, error)
	onSnoozeWakeNotify          func(mail.NewMailEvent)
	onMenuSync                  func()

	// 联系人往来邮件弹窗与独立通讯录管理
	contactDialogOpen        *myui.Signal[bool]
	contactDialogName        *myui.Signal[string]
	contactDialogEmail       *myui.Signal[string]
	contactDialogSearch      *myui.Signal[string]
	contactDialogMultiSelect *myui.Signal[bool]
	contactDialogSelectedIDs *myui.Signal[map[string]bool]
	contactDialogAnchorID    *myui.Signal[string]
	contactDialogConfirmPerm *myui.Signal[bool]
	contactSearchQuery     *myui.Signal[string]
	contactSearchHits      *myui.Signal[map[string]bool]
	contacts               *contactsState

	// 本地 FTS5 搜索与云端搜索防抖及并发取消控制（仅在用户输入/回车搜索时临时运行，零常驻轮询）
	localSearchMu       sync.Mutex
	localSearchSeq      uint64
	localSearchCancel   context.CancelFunc
	localSearchTimer    *time.Timer
	contactSearchMu     sync.Mutex
	contactSearchSeq    uint64
	contactSearchCancel context.CancelFunc
	contactSearchTimer  *time.Timer
	searchOpMu          sync.Mutex
	searchOpSeq         uint64
	searchOpCancel      context.CancelFunc
	searchDebounceTimer *time.Timer

	// 稍后提醒零轮询单次定时器控制（仅指向全局最早到期邮件，无待提醒邮件时零定时器运行）
	snoozeMu    sync.Mutex
	snoozeTimer *time.Timer
	snoozeSeq   uint64

	// 主窗口上次大小、位置与最大化状态记忆（重启后精确还原）
	winGeomMu   sync.Mutex
	winWidth    int
	winHeight   int
	winX        int
	winY        int
	winHasPos   bool
	winMaxed    bool

	// 派生 Memo
	sidebarBadges       *myui.Memo[sidebarBadgeIndex]
	messageIdxByID      *myui.Memo[map[string]int]
	filteredGroups      *myui.Memo[[]MessageGroup]
	filteredGroupByLead *myui.Memo[map[string]MessageGroup]
	filteredMessages    *myui.Memo[[]mail.Message]
	filteredIDs         *myui.Memo[[]string]
	filteredByID        *myui.Memo[map[string]mail.Message]
	knownContacts       *myui.Memo[[]ContactEntry]
	contactNameMap      *myui.Memo[map[string]string]
	inboxCount          *myui.Memo[int]
	unreadCount         *myui.Memo[int]
	flaggedCount        *myui.Memo[int]
	snoozedCount        *myui.Memo[int]
	draftsCount         *myui.Memo[int]
	selectedGroup       *myui.Memo[*MessageGroup]
	expandedReaderID    *myui.Memo[string]
	selectedMessage     *myui.Memo[*mail.Message]
	activeFilterN       *myui.Memo[int]
}

// acctFolderKey 作为零分配复合哈希键替代 "acct\x00folder" 字符串拼接。
type acctFolderKey struct {
	acctID   string
	folderID string
}

// sidebarBadgeIndex 在单趟线性扫描内一次性汇总全局快捷视图、所有账号及所有文件夹的未读与徽章计数，
// 将 O((A + F + 4) * N) 重复遍历降为单趟 O(N)，使侧边栏所有徽章均为 O(1) 查表。
type sidebarBadgeIndex struct {
	inboxUnread  int
	allUnread    int
	flaggedCount int
	snoozedCount int
	draftsCount  int
	acctUnread   map[string]int
	folderUnread map[acctFolderKey]int
}

// readerCollapsedSentinel 标记用户在聚合阅读区主动收起全部邮件卡片的状态。
const readerCollapsedSentinel = "__plume_reader_collapsed__"

// MessageGroupKind 表示列表项对应的聚合维度。
type MessageGroupKind int

const (
	GroupNone   MessageGroupKind = iota // 单封邮件
	GroupThread                         // 按主题会话聚合
	GroupSender                         // 按发件人聚合
)

// MessageGroup 表示聚合后的一组邮件，组内按时间降序排列（Messages[0] 为最新一封）。
type MessageGroup struct {
	Key             string
	Kind            MessageGroupKind
	LeadID          string
	Lead            mail.Message
	Title           string
	AccountID       string
	AccountLabel    string
	AccountColorHex string
	SenderKey       string
	SenderName      string
	SenderEmail     string
	Messages        []mail.Message
}

// AggregatedSenderItem 用于设置页展示已开启按发件人聚合的条目。
type AggregatedSenderItem struct {
	Key   string
	Name  string
	Email string
}

// ContactEntry 表示融合通讯录与历史往来邮件的高频联系人（用于自动补全与往来邮件查看）。
type ContactEntry struct {
	Name      string
	Email     string
	Count     int
	ColorHex  string
	Group     string
	Starred   bool
	Manual    bool
	Ambiguous bool // 多发件人共用地址（如 JIRA/系统通知邮箱），不用于覆写单封邮件原始发件人名
}

// NewMailModel 构建响应式状态模型；engine 可为空（单测/演示模式）。
func NewMailModel(engine *mail.Engine, forceDemo bool) *MailModel {
	var prefs store.Prefs
	var realAccts []mail.AccountConfig
	var realMsgs []mail.Message
	var foldersMap = map[string][]mail.Folder{}

	if engine != nil {
		prefs = engine.Store().LoadPrefs()
		realAccts = engine.Accounts()
		realMsgs = engine.AllMessages()
		for _, a := range realAccts {
			foldersMap[a.ID] = engine.FoldersFor(a.ID)
		}
	} else {
		prefs = store.Prefs{
			ThemeMode:           "system",
			UIStyle:             store.UIStyleClassic,
			SidebarWidth:        252,
			ListWidth:           364,
			AggregatedSenders:   map[string]bool{},
			AutoSyncMinutes:     3,
			ListDensity:         "comfortable",
			GroupByThread:       false,
			MarkReadOnOpen:      true,
			BlockRemoteImages:   false,
			IncludeQuoteOnReply: true,
			ConfirmBeforeSend:   false,
			SignatureEnabled:    false,
			SignatureText:       "",
			AIProvider:          "deepseek",
			NotifyEnabled:       true,
			NotifySystem:        true,
			NotifyInAppPopup:    true,
			NotifyPreview:       true,
			NotifySound:         true,
		}
	}

	initThemeMode := prefs.ThemeMode
	if initThemeMode != "light" && initThemeMode != "dark" && initThemeMode != "system" {
		initThemeMode = "system"
	}
	initUIStyle := store.NormalizeUIStyle(prefs.UIStyle)
	initDark := initThemeMode == "dark"

	initDensity := prefs.ListDensity
	if initDensity != "comfortable" && initDensity != "compact" {
		initDensity = "comfortable"
	}
	initAutoSync := prefs.AutoSyncMinutes
	if initAutoSync < 0 {
		initAutoSync = 3
	}
	initSyncLimit := prefs.SyncLimit
	if initSyncLimit <= 0 {
		initSyncLimit = 50
	}
	initAILang := prefs.AILanguage
	if initAILang != "auto" && initAILang != "zh" && initAILang != "en" {
		initAILang = "auto"
	}
	initAIStyle := prefs.AIStyle
	if initAIStyle != "concise" && initAIStyle != "detailed" && initAIStyle != "action" {
		initAIStyle = "concise"
	}
	var initStorage mail.LocalStorageStats
	if engine != nil && engine.Store() != nil {
		st := engine.Store()
		initStorage = mail.InspectLocalStorageDirs(st.CacheDir(), st.LogsDir())
	}

	initAIProvider := strings.TrimSpace(prefs.AIProvider)
	if initAIProvider == "" {
		initAIProvider = "deepseek"
	}
	aiPreset := ai.PresetByID(initAIProvider)
	initAIBaseURL := strings.TrimSpace(prefs.AIBaseURL)
	if initAIBaseURL == "" {
		initAIBaseURL = aiPreset.BaseURL
	}
	initAIModel := strings.TrimSpace(prefs.AIModel)
	if initAIModel == "" {
		initAIModel = aiPreset.DefaultModel
	}
	initAIProviderConfigs := make(map[string]store.AIProviderConfig, len(prefs.AIProviderConfigs)+1)
	for k, v := range prefs.AIProviderConfigs {
		id := strings.TrimSpace(k)
		if id == "" {
			continue
		}
		baseURL := strings.TrimSpace(v.BaseURL)
		model := strings.TrimSpace(v.Model)
		if baseURL == "" && model == "" {
			continue
		}
		initAIProviderConfigs[id] = store.AIProviderConfig{BaseURL: baseURL, Model: model}
	}
	// 兼容旧版仅保存顶层 AIProvider/AIBaseURL/AIModel 的配置，确保切走再切回时保留原模型与地址。
	if curCfg, ok := initAIProviderConfigs[initAIProvider]; !ok || (curCfg.BaseURL == "" && curCfg.Model == "") {
		initAIProviderConfigs[initAIProvider] = store.AIProviderConfig{
			BaseURL: initAIBaseURL,
			Model:   initAIModel,
		}
	} else {
		if curCfg.BaseURL == "" {
			curCfg.BaseURL = initAIBaseURL
		}
		if curCfg.Model == "" {
			curCfg.Model = initAIModel
		}
		initAIProviderConfigs[initAIProvider] = curCfg
	}

	// 仅在显式 --demo 或单测 forceDemo 时进入演示模式；全新安装无账号时保持干净空态，绝不注入假示例数据。
	demo := forceDemo

	initAIConfigured := false
	if engine != nil && !demo {
		if loadSavedAIKeyFor(engine.Store(), initAIProvider, initAIBaseURL, true) != "" {
			initAIConfigured = true
		} else if isLocalAIBaseURL(initAIBaseURL) && initAIModel != "" {
			initAIConfigured = true
		}
	}
	initAccts := realAccts
	initMsgs := realMsgs
	if demo {
		initAccts = mail.DemoAccounts()
		initMsgs = mail.DemoMessages()
	}

	initSelected := ""
	if len(initMsgs) > 0 {
		if demo && len(initMsgs) > 1 {
			initSelected = initMsgs[1].ID // 默认聚焦 Craft 3.0，1:1 呼应原型首屏
		} else {
			initSelected = initMsgs[0].ID
		}
	}

	initExpanded := map[string]bool{}
	if len(initAccts) > 0 {
		initExpanded[initAccts[0].ID] = true
	}

	defaultFrom := ""
	if len(initAccts) > 0 {
		defaultFrom = initAccts[0].ID
		for _, a := range initAccts {
			if a.IsDefault {
				defaultFrom = a.ID
				break
			}
		}
	}

	initAcctSigs := make(map[string]store.AccountSignature, len(prefs.AccountSignatures))
	for k, v := range prefs.AccountSignatures {
		txt := strings.TrimSpace(v.Text)
		if txt == "" {
			continue
		}
		initAcctSigs[k] = store.AccountSignature{Enabled: v.Enabled, Text: txt}
	}
	// 兼容迁移旧版全局签名到现有账号
	if len(initAcctSigs) == 0 && strings.TrimSpace(prefs.SignatureText) != "" {
		legacyTxt := strings.TrimSpace(prefs.SignatureText)
		for _, a := range initAccts {
			initAcctSigs[a.ID] = store.AccountSignature{
				Enabled: prefs.SignatureEnabled,
				Text:    legacyTxt,
			}
		}
	}
	initSigEditAcct := defaultFrom
	if initSigEditAcct == "" && len(initAccts) > 0 {
		initSigEditAcct = initAccts[0].ID
	}
	initSigCfg := initAcctSigs[initSigEditAcct]

	m := &MailModel{
		engine:                 engine,
		htmlView:               myui.NewSignal[*mygo.WebView](nil),
		composeEditorView:      myui.NewSignal[*mygo.WebView](nil),
		composeQuoteView:       myui.NewSignal[*mygo.WebView](nil),
		stopCh:                 make(chan struct{}),
		demoLocked:             demo,
		accounts:               myui.NewSignalFunc(initAccts, nil),
		foldersByAcct:          myui.NewSignalFunc(foldersMap, nil),
		messages:               myui.NewSignalFunc(initMsgs, nil),
		isDemoMode:             myui.NewSignal(demo),
		activeScope:            myui.NewSignal(ScopeQuick),
		activeView:             myui.NewSignal(ViewAllInbox),
		activeAccountID:        myui.NewSignal(""),
		activeFolderID:         myui.NewSignal(""),
		activeFolderTxt:        myui.NewSignal(""),
		searchQuery:            myui.NewSignal(""),
		searchField:            myui.NewSignal(mail.SearchFieldAll),
		localSearchQuery:       myui.NewSignal(""),
		localSearchField:       myui.NewSignal(mail.SearchFieldAll),
		localSearchHits:        myui.NewSignalFunc(map[string]bool{}, nil),
		localSearchExcerpts:    myui.NewSignalFunc(map[string]string{}, nil),
		remoteSearchBusy:       myui.NewSignal(false),
		remoteSearchQuery:      myui.NewSignal(""),
		remoteSearchField:      myui.NewSignal(mail.SearchFieldAll),
		remoteSearchHits:       myui.NewSignalFunc(map[string]bool{}, nil),
		remoteSearchExcerpts:   myui.NewSignalFunc(map[string]string{}, nil),
		selectedID:             myui.NewSignal(initSelected),
		activeReaderID:         myui.NewSignal(initSelected),
		selectedIDs:            myui.NewSignalFunc(map[string]bool{}, nil),
		multiSelectMode:        myui.NewSignal(false),
		selectionAnchorID:      initSelected,
		readerScroll:           myui.NewScrollState(),
		listScrollReq:          myui.NewSignal(listScrollRequest{}),
		folderLoadingMore:      myui.NewSignal(false),
		folderHasMore:          myui.NewSignal(false),
		folderLoadedCount:      myui.NewSignal(0),
		folderTotalCount:       myui.NewSignal(0),
		filterOnlyUnread:       myui.NewSignal(false),
		filterOnlyAttach:       myui.NewSignal(false),
		filterOnlyStar:         myui.NewSignal(false),
		unreadStickyIDs:        myui.NewSignalFunc(map[string]bool{}, nil),
		sortMode:               myui.NewSignal("newest"),
		syncing:                myui.NewSignal(false),
		syncStatus:             myui.NewSignal(""),
		syncFolderCounts:       map[string]int{},
		syncRoleCounts:         map[mail.FolderRole]int{},
		syncingFolders:         myui.NewSignalFunc(map[string]bool{}, nil),
		syncingRoles:           myui.NewSignalFunc(map[mail.FolderRole]bool{}, nil),
		syncingGlobalInbox:     myui.NewSignal(false),
		refreshAngle:           myui.NewSignal[float32](0),
		fullSyncActive:         myui.NewSignal(false),
		fullSyncScopeKey:       myui.NewSignal(""),
		fullSyncSynced:         myui.NewSignal(0),
		fullSyncTotal:          myui.NewSignal(0),
		sidebarCollapsed:       myui.NewSignal(prefs.SidebarCollapsed),
		sidebarWidth:           myui.NewSignal(prefs.SidebarWidth),
		listWidth:              myui.NewSignal(prefs.ListWidth),
		expandedAcct:           myui.NewSignalFunc(initExpanded, nil),
		themeMode:              myui.NewSignal(initThemeMode),
		uiStyle:                myui.NewSignal(initUIStyle),
		darkMode:               myui.NewSignal(initDark),
		listDensity:            myui.NewSignal(initDensity),
		showListAvatars:        myui.NewSignal(!prefs.HideListAvatars),
		listServiceIcons:       myui.NewSignal(prefs.ListServiceIcons),
		hideDockIcon:           myui.NewSignal(prefs.HideDockIcon),
		autoSyncMinutes:        myui.NewSignal(initAutoSync),
		syncLimit:              myui.NewSignal(initSyncLimit),
		groupByThread:          myui.NewSignal(prefs.GroupByThread),
		markReadOnOpen:         myui.NewSignal(prefs.MarkReadOnOpen),
		blockRemoteImages:      myui.NewSignal(prefs.BlockRemoteImages),
		includeQuoteOnReply:    myui.NewSignal(prefs.IncludeQuoteOnReply),
		confirmBeforeSend:      myui.NewSignal(prefs.ConfirmBeforeSend),
		confirmSendPending:     myui.NewSignal(false),
		signatureEnabled:       myui.NewSignal(initSigCfg.Enabled),
		signatureText:          myui.NewSignal(initSigCfg.Text),
		sigEditAccountID:       myui.NewSignal(initSigEditAcct),
		accountSignatures:      myui.NewSignalFunc(initAcctSigs, nil),
		aiSummaryOpen:          myui.NewSignal(false),
		metaExpanded:           myui.NewSignal(true),
		preferPlainText:        myui.NewSignal(prefs.PreferPlainText),
		htmlBodyHeight:         myui.NewSignal[float32](540),
		composeEditorHeight:    myui.NewSignal[float32](180),
		composeQuoteHeight:     myui.NewSignal[float32](360),
		aggregatedSenders:      myui.NewSignalFunc(prefs.AggregatedSenders, nil),
		winWidth:               prefs.WindowWidth,
		winHeight:              prefs.WindowHeight,
		winX:                   prefs.WindowX,
		winY:                   prefs.WindowY,
		winHasPos:              prefs.WindowHasPos,
		winMaxed:               prefs.WindowMaximized,
		aiSettingsSubTab:       myui.NewSignal("provider"),
		savedAIProvider:        initAIProvider,
		savedAIBaseURL:         initAIBaseURL,
		savedAIModel:           initAIModel,
		aiProviderConfigs:      initAIProviderConfigs,
		aiFetchedModels:        map[string][]string{},
		aiProvider:             myui.NewSignal(initAIProvider),
		aiBaseURL:              myui.NewSignal(initAIBaseURL),
		aiModel:                myui.NewSignal(initAIModel),
		aiAPIKeyInput:          myui.NewSignal(""),
		aiShowAPIKey:           myui.NewSignal(false),
		aiKeyConfigured:        myui.NewSignal(initAIConfigured),
		aiLanguage:             myui.NewSignal(initAILang),
		aiStyle:                myui.NewSignal(initAIStyle),
		aiAutoSummary:          myui.NewSignal(prefs.AIAutoSummary),
		aiCustomPrompt:         myui.NewSignal(prefs.AICustomPrompt),
		aiAvailableModels:      myui.NewSignalFunc([]string(nil), slices.Equal),
		aiModelsLoading:        myui.NewSignal(false),
		aiModelsErr:            myui.NewSignal(""),
		aiModelFilter:          myui.NewSignal(""),
		aiTesting:              myui.NewSignal(false),
		aiTestMsg:              myui.NewSignal(""),
		aiTestErr:              myui.NewSignal(""),
		aiSummaries:            myui.NewSignalFunc(map[string]ai.SummaryResult{}, nil),
		aiSummaryLoading:       myui.NewSignal(false),
		aiSummaryErr:           myui.NewSignal(""),
		cliAccessMode:          myui.NewSignal(store.NormalizeCLIAccessMode(prefs.CLIAccessMode)),
		cliLinkPath:            myui.NewSignal(strings.TrimSpace(prefs.CLILinkPath)),
		cliListenAddr:          myui.NewSignal(""),
		cliStatusText:          myui.NewSignal(defaultCLIStatusText(prefs.CLIAccessMode)),
		cliStatusErr:           myui.NewSignal(""),
		contextMenu:            newMailContextMenuState(),
		sidebarMenu:            newSidebarContextMenuState(),
		folderDialogOpen:       myui.NewSignal(false),
		folderDialogMode:       myui.NewSignal("create"),
		folderDialogAcctID:     myui.NewSignal(""),
		folderDialogFolderID:   myui.NewSignal(""),
		folderDialogOldName:    myui.NewSignal(""),
		folderDialogName:       myui.NewSignal(""),
		folderDialogErr:        myui.NewSignal(""),
		folderDialogBusy:       myui.NewSignal(false),
		autoRules:              myui.NewSignalFunc(initAutoRules(engine), slices.Equal),
		folderOrders:           myui.NewSignalFunc(cloneFolderOrders(prefs.FolderOrders), nil),
		rulesFilterAcctID:      myui.NewSignal(""),
		ruleRunningID:          myui.NewSignal(""),
		ruleDialogOpen:         myui.NewSignal(false),
		ruleDialogAcctID:       myui.NewSignal(""),
		ruleDialogMatchType:    myui.NewSignal(mail.RuleMatchSender),
		ruleDialogValue:        myui.NewSignal(""),
		ruleDialogDisplay:      myui.NewSignal(""),
		ruleDialogTargetID:     myui.NewSignal(""),
		ruleDialogApplyNow:     myui.NewSignal(true),
		ruleDialogErr:          myui.NewSignal(""),
		ruleDialogBusy:         myui.NewSignal(false),
		attachContextMenu:      newAttachmentContextMenuState(),
		savedAttachPaths:       map[string]string{},
		hoveredMessageID:       myui.NewSignal(""),
		toolbarHoveredID:       myui.NewSignal(""),
		toolbarConfirmID:       myui.NewSignal(""),
		listToolbarHoveredID:   myui.NewSignal(""),
		listToolbarConfirmID:   myui.NewSignal(""),
		sidebarConfirmID:       myui.NewSignal(""),
		otpCopiedKey:           myui.NewSignal(""),
		unsubscribeStates:      myui.NewSignalFunc(map[string]unsubscribeUIState{}, nil),
		composeSendState:       myui.NewSignal(ActionIdle),
		composeDraftState:      myui.NewSignal(ActionIdle),
		aiModelsState:          myui.NewSignal(ActionIdle),
		aiTestState:            myui.NewSignal(ActionIdle),
		aiSaveState:            myui.NewSignal(ActionIdle),
		aiPromptSaveState:      myui.NewSignal(ActionIdle),
		imapTestState:          myui.NewSignal(ActionIdle),
		imapSaveState:          myui.NewSignal(ActionIdle),
		imapAddState:           myui.NewSignal(ActionIdle),
		oauthReauthState:       myui.NewSignal(ActionIdle),
		updateCheckState:       myui.NewSignal(ActionIdle),
		cleanupTrashState:      myui.NewSignal(ActionIdle),
		cleanupPermState:       myui.NewSignal(ActionIdle),
		sigSaveState:           myui.NewSignal(ActionIdle),
		cacheClearState:        myui.NewSignal(ActionIdle),
		logClearState:          myui.NewSignal(ActionIdle),
		storageStats:           myui.NewSignal(initStorage),
		cleanupAccountID:       myui.NewSignal(""),
		cleanupMode:            myui.NewSignal(mail.CleanupModeLarge),
		cleanupMinSizeMB:       myui.NewSignal(1),
		cleanupOlderDays:       myui.NewSignal(0),
		cleanupSkipStarred:     myui.NewSignal(true),
		cleanupSelectedIDs:     myui.NewSignalFunc(map[string]bool{}, nil),
		cleanupRunning:         myui.NewSignal(false),
		cleanupProgressText:    myui.NewSignal(""),
		cleanupConfirmPerm:     myui.NewSignal(false),
		composeMenuOpen:        myui.NewSignal(false),
		sortMenuOpen:           myui.NewSignal(false),
		filterMenuOpen:         myui.NewSignal(false),
		clearFolderMenuOpen:    myui.NewSignal(false),
		clearFolderConfirmMode: myui.NewSignal(""),
		clearFolderBusy:        myui.NewSignal(false),
		snoozeMenuOpen:         myui.NewSignal(false),
		moreMenuOpen:           myui.NewSignal(false),
		composeOpen:                  myui.NewSignal(false),
		composeFromMenuOpen:          myui.NewSignal(false),
		composeCcExpanded:            myui.NewSignal(false),
		composeContactPickerOpen:     myui.NewSignal(false),
		composeContactPickerTarget:   myui.NewSignal("to"),
		composeContactPickerQuery:    myui.NewSignal(""),
		composeContactPickerSelected: myui.NewSignalFunc(map[string]bool{}, nil),
		composeTitle:                 myui.NewSignal("新建邮件"),
		composeFromID:          myui.NewSignal(defaultFrom),
		composeTo:              myui.NewSignal(""),
		composeCc:              myui.NewSignal(""),
		composeSubject:         myui.NewSignal(""),
		composeBody:            myui.NewSignal(""),
		composeBodyHTML:        myui.NewSignal(""),
		composeMentionContext:  myui.NewSignal(""),
		composeEditorSeq:       myui.NewSignal[uint64](0),
		composeQuotedHeader:    myui.NewSignal(""),
		composeQuotedMeta:      myui.NewSignal(""),
		composeQuotedBody:      myui.NewSignal(""),
		composeQuotedHTML:      myui.NewSignal(""),
		composeIncludeQuote:    myui.NewSignal(true),
		composeInReplyTo:       myui.NewSignal(""),
		composeReferences:      myui.NewSignal(""),
		composeThreadID:        myui.NewSignal(""),
		composeSending:         myui.NewSignal(false),
		draftAttachmentStatus:  myui.NewSignal(""),
		draftMissing:           myui.NewSignalFunc([]draftAttachment(nil), nil),
		composeSigEnabled:      myui.NewSignal(false),
		composeSigText:         myui.NewSignal(""),
		composeAttachments:     myui.NewSignalFunc([]mail.OutgoingAttachment(nil), nil),
		manageAccountsOpen:     myui.NewSignal(false),
		manageSelectedID:       myui.NewSignal(""),
		addProviderType:        myui.NewSignal(mail.ProviderGmail),
		imapEmail:              myui.NewSignal(""),
		imapPassword:           myui.NewSignal(""),
		imapDisplayName:        myui.NewSignal(""),
		imapLabel:              myui.NewSignal("Gmail"),
		imapColorHex:           myui.NewSignal("#EA4335"),
		imapIsDefault:          myui.NewSignal(false),
		imapHost:               myui.NewSignal("imap.gmail.com"),
		imapPort:               myui.NewSignal("993"),
		imapTLS:                myui.NewSignal(mail.EncryptionTLS),
		smtpHost:               myui.NewSignal("smtp.gmail.com"),
		smtpPort:               myui.NewSignal("465"),
		smtpTLS:                myui.NewSignal(mail.EncryptionTLS),
		imapAdvancedOpen:       myui.NewSignal(false),
		imapBusy:               myui.NewSignal(false),
		imapTesting:            myui.NewSignal(false),
		imapPendingHint:        myui.NewSignal(""),
		imapError:              myui.NewSignal(""),
		imapSuccess:            myui.NewSignal(""),
		oauthClientID:          myui.NewSignal(""),
		oauthTenantID:          myui.NewSignal(""),
		oauthGuideOpen:         myui.NewSignal(false),
		oauthStatusText:        myui.NewSignal(""),
		settingsOpen:           myui.NewSignal(false),
		settingsTab:            myui.NewSignal("general"),
		settingsAccountsMode:   myui.NewSignal(""),
		notifyEnabled:          myui.NewSignal(prefs.NotifyEnabled),
		notifySystem:           myui.NewSignal(prefs.NotifySystem),
		notifyInAppPopup:       myui.NewSignal(prefs.NotifyInAppPopup),
		notifyPreview:          myui.NewSignal(prefs.NotifyPreview),
		notifySound:            myui.NewSignal(prefs.NotifySound),
		notifySysSupported:     myui.NewSignal(true),
		notifyTestState:        myui.NewSignal(ActionIdle),
		notifyTestMsg:          myui.NewSignal(""),
		notifyTestErr:          myui.NewSignal(""),
		updatePolicy:           myui.NewSignal(normalizeUpdatePolicy(prefs.UpdatePolicy)),
		updateAutoRestartState: myui.NewSignal(autoRestartStateNone),
		checkingUpdateSig:      myui.NewSignal(false),
		updateNativeEnabledSig: myui.NewSignal(false),
		updateAvailableSig:     myui.NewSignal(""),
		updateInstalledSig:     myui.NewSignal(false),
		updateInstalledVerSig:  myui.NewSignal(""),
		updateCanReinstallSig:  myui.NewSignal(false),
		updateDownloadingSig:   myui.NewSignal(false),
		updateDownloadedSig:    myui.NewSignal[int64](0),
		updateTotalSig:         myui.NewSignal[int64](0),
		updateMaxRatioSig:      myui.NewSignal[float64](0),
		updateNotesSig:         myui.NewSignal(""),
		updateExpandedVers:     myui.NewSignalFunc(map[string]bool{}, nil),
		updateErrSig:           myui.NewSignal(""),
		updateResultSig:        myui.NewSignal[*updater.CheckResult](nil),
		autoRestartDelay:       updateAutoRestartDelay,
		palette:                command.NewState(),
		toastSig:               myui.NewSignal(toastEvent{}),
		newMailPopup:           myui.NewSignal[*NewMailPopupItem](nil),
		contactDialogOpen:        myui.NewSignal(false),
		contactDialogName:        myui.NewSignal(""),
		contactDialogEmail:       myui.NewSignal(""),
		contactDialogSearch:      myui.NewSignal(""),
		contactDialogMultiSelect: myui.NewSignal(false),
		contactDialogSelectedIDs: myui.NewSignalFunc(map[string]bool{}, nil),
		contactDialogAnchorID:    myui.NewSignal(""),
		contactDialogConfirmPerm: myui.NewSignal(false),
		contactSearchQuery:     myui.NewSignal(""),
		contactSearchHits:      myui.NewSignalFunc(map[string]bool{}, nil),
	}

	m.initProxyState(prefs)
	m.initContactsState(engine, demo)
	m.initMemos()
	m.refreshBgSnapshot()
	m.ProcessDueSnoozes(time.Now())
	return m
}

// refreshBgSnapshot 必须在 UI 主线程调用，将后台协程需要读取的配置打包为不可变快照原子发布。
func (m *MailModel) refreshBgSnapshot() {
	if m == nil {
		return
	}
	snap := &bgRuntimeSnapshot{
		AutoSyncMinutes:    m.autoSyncMinutes.Peek(),
		Syncing:            m.syncing.Peek(),
		SyncLimit:          m.syncLimit.Peek(),
		NotifyEnabled:      m.notifyEnabled.Peek(),
		NotifySystem:       m.notifySystem.Peek(),
		NotifyInAppPopup:   m.notifyInAppPopup.Peek(),
		NotifySysSupported: m.notifySysSupported.Peek(),
		NotifyPreview:      m.notifyPreview.Peek(),
		NotifySound:        m.notifySound.Peek(),
		IsSmartisan:        m.IsSmartisanPeek(),
		IsDemoMode:         m.isDemoMode.Peek(),
		UpdatePolicy:       m.updatePolicy.Peek(),
	}
	m.bgSnap.Store(snap)
}

// BackgroundSnapshot 返回线程安全的不可变配置快照，供后台 goroutine 无锁安全读取。
func (m *MailModel) BackgroundSnapshot() bgRuntimeSnapshot {
	if m == nil {
		return bgRuntimeSnapshot{}
	}
	if p := m.bgSnap.Load(); p != nil {
		return *p
	}
	return bgRuntimeSnapshot{}
}

func (m *MailModel) initMemos() {
	m.activeFolderSyncing = myui.NewMemo(func() bool {
		scope := m.activeScope.Get()
		if scope == ScopeAccountFolder {
			acctID := m.activeAccountID.Get()
			folderID := strings.TrimSpace(m.activeFolderID.Get())
			if folderID == "" {
				folderID = "INBOX"
			}
			if m.syncingFolders.Get()[acctID+"\x00"+folderID] {
				return true
			}
			if strings.EqualFold(folderID, "INBOX") && m.syncingGlobalInbox.Get() {
				return true
			}
			return false
		}
		if role := quickViewFolderRole(m.activeView.Get()); role != "" {
			return m.syncingRoles.Get()[role]
		}
		return m.syncingGlobalInbox.Get()
	})

	m.activeFolderFullSyncing = myui.NewMemo(func() bool {
		if !m.fullSyncActive.Get() {
			return false
		}
		key := m.fullSyncScopeKey.Get()
		return key != "" && key == m.currentFullSyncScopeKeyReactive()
	})

	// 除收件箱/未读/红旗外的文件夹才允许一键清空，严防误删收件箱邮件
	m.canClearCurrentFolder = myui.NewMemo(func() bool {
		if m.activeScope.Get() == ScopeAccountFolder {
			acctID := strings.TrimSpace(m.activeAccountID.Get())
			folderID := strings.TrimSpace(m.activeFolderID.Get())
			if acctID == "" || folderID == "" || strings.EqualFold(folderID, "INBOX") {
				return false
			}
			for _, f := range m.foldersByAcct.Get()[acctID] {
				if f.ID == folderID {
					return f.Role != mail.RoleInbox
				}
			}
			return true
		}
		switch m.activeView.Get() {
		case ViewSent, ViewDrafts, ViewArchive, ViewTrash:
			return true
		default:
			return false
		}
	})

	m.currentFolderIsTrash = myui.NewMemo(func() bool {
		if m.activeScope.Get() == ScopeAccountFolder {
			acctID := strings.TrimSpace(m.activeAccountID.Get())
			folderID := strings.TrimSpace(m.activeFolderID.Get())
			for _, f := range m.foldersByAcct.Get()[acctID] {
				if f.ID == folderID {
					return f.Role == mail.RoleTrash
				}
			}
			return false
		}
		return m.activeView.Get() == ViewTrash
	})

	// 单趟扫描共享徽章索引与 O(1) 邮件 ID 索引
	m.sidebarBadges = myui.NewMemoFunc(func() sidebarBadgeIndex {
		return computeSidebarBadgeIndex(m.messages.Get(), m.foldersByAcct.Get())
	}, nil)

	m.messageIdxByID = myui.NewMemoFunc(func() map[string]int {
		msgs := m.messages.Get()
		idx := make(map[string]int, len(msgs))
		for i := range msgs {
			idx[msgs[i].ID] = i
		}
		return idx
	}, nil)

	// 所有收件箱 / 未读 / 红旗 / 稍后处理 / 草稿徽章均直接 O(1) 复用单趟扫描结果
	m.inboxCount = myui.NewMemo(func() int { return m.sidebarBadges.Get().inboxUnread })
	m.unreadCount = myui.NewMemo(func() int { return m.sidebarBadges.Get().allUnread })
	m.flaggedCount = myui.NewMemo(func() int { return m.sidebarBadges.Get().flaggedCount })
	m.snoozedCount = myui.NewMemo(func() int { return m.sidebarBadges.Get().snoozedCount })
	m.draftsCount = myui.NewMemo(func() int { return m.sidebarBadges.Get().draftsCount })

	m.activeFilterN = myui.NewMemo(func() int {
		n := 0
		if m.filterOnlyUnread.Get() {
			n++
		}
		if m.filterOnlyAttach.Get() {
			n++
		}
		if m.filterOnlyStar.Get() {
			n++
		}
		return n
	})

	m.filteredGroups = myui.NewMemoFunc(func() []MessageGroup {
		scope := m.activeScope.Get()
		view := m.activeView.Get()
		acctID := m.activeAccountID.Get()
		folderID := m.activeFolderID.Get()
		q := strings.ToLower(strings.TrimSpace(m.searchQuery.Get()))
		searchField := mail.NormalizeSearchField(m.searchField.Get())
		localQ := m.localSearchQuery.Get()
		localField := mail.NormalizeSearchField(m.localSearchField.Get())
		localHits := m.localSearchHits.Get()
		remoteQ := m.remoteSearchQuery.Get()
		remoteField := mail.NormalizeSearchField(m.remoteSearchField.Get())
		remoteHits := m.remoteSearchHits.Get()
		onlyUnread := m.filterOnlyUnread.Get()
		onlyAttach := m.filterOnlyAttach.Get()
		onlyStar := m.filterOnlyStar.Get()
		stickyUnread := m.unreadStickyIDs.Get()
		sortMode := m.sortMode.Get()
		groupThread := m.groupByThread.Get()
		aggSenders := m.aggregatedSenders.Get()

		var activeFolderRole mail.FolderRole
		if scope == ScopeAccountFolder && acctID != "" && folderID != "" {
			for _, f := range m.foldersByAcct.Get()[acctID] {
				if f.ID == folderID {
					activeFolderRole = f.Role
					break
				}
			}
		}

		list := m.messages.Get()
		out := make([]mail.Message, 0, len(list))
		var seenQuick map[string]bool
		if scope != ScopeAccountFolder || folderID == "" {
			seenQuick = make(map[string]bool, len(list))
		}
		for i := range list {
			e := &list[i]
			if acctID != "" && e.AccountID != acctID {
				continue
			}
			isStickyUnread := stickyUnread[e.ID]
			if scope == ScopeAccountFolder && folderID != "" {
				if !matchAccountFolder(*e, folderID, activeFolderRole) {
					continue
				}
				// 常规收件箱文件夹默认暂隐尚未到期的「稍后提醒」邮件（主动搜索时依然可检索命中）
				if q == "" && activeFolderRole == mail.RoleInbox && !e.SnoozedUntil.IsZero() {
					continue
				}
			} else {
				// 在「所有收件箱」输入搜索词时，跨目录检索全部非废纸篓/非垃圾邮件（含收件箱、已发送、归档等）
				if q != "" && view == ViewAllInbox {
					if e.Deleted || e.FolderRole == mail.RoleTrash || e.FolderRole == mail.RoleSpam {
						continue
					}
				} else if view == ViewAllUnread && isStickyUnread {
					// 在「所有未读」里点开阅读刚标为已读的邮件，本会话内继续保留在列表中直到切走或刷新
					if e.Archived || e.Deleted || e.FolderRole == mail.RoleSpam {
						continue
					}
				} else if !matchQuickView(*e, view) {
					continue
				}
				// 全局快捷视图对跨 Gmail 多标签（如 INBOX 与 所有邮件）同一封邮件去重
				if !markUniqueMsg(seenQuick, *e) {
					continue
				}
			}
			if onlyUnread && !e.Unread && !isStickyUnread {
				continue
			}
			if onlyAttach && !e.HasAttach {
				continue
			}
			if onlyStar && !e.Starred {
				continue
			}
			if q != "" {
				matchedLocal := mail.MessageMatchesSearchField(*e, q, searchField)
				matchedLocalFTS := localQ == q && localField == searchField && localHits[e.ID]
				// 头字段与附件拥有完整元数据，仅信任本地核验结果，防止异常邮局脏数据污染列表；
				// 全部/正文模式下，远端候选已由 IMAP 侧完成正文分段严格核验，
				// 若本地正文已完整加载（驻留内存或已索引至 FTS5 且当前 FTS 已查完），不再盲信远端命中。
				allowRemoteTrust := searchField == mail.SearchFieldAll || searchField == mail.SearchFieldBody
				matchedRemote := allowRemoteTrust && remoteQ == q && remoteField == searchField && remoteHits[e.ID]
				if matchedRemote && !e.BodyTruncated {
					if e.BodyText != "" || e.BodyHTML != "" {
						matchedRemote = false
					} else if e.BodyFullLoaded && e.BodyTextRef != "" && localQ == q && localField == searchField {
						matchedRemote = false
					}
				}
				if !matchedLocal && !matchedLocalFTS && !matchedRemote {
					continue
				}
			}
			out = append(out, *e)
		}

		// 按发件人聚合优先于按引用链会话聚合；组内统一按时间降序排列（最新一封置顶）
		groups := make([]MessageGroup, 0, len(out))
		groupIdx := make(map[string]int, len(out))
		hasAggSenders := len(aggSenders) > 0
		var threadKeys []string
		if groupThread && len(out) > 1 {
			threadKeys = computeThreadGroupKeys(out)
		}
		for i := range out {
			e := &out[i]
			var sKey string
			kind := GroupNone
			key := "single\x00" + e.ID
			if hasAggSenders {
				sKey = senderAggregateKey(e.FromName, e.FromEmail)
				if isSenderAggregated(aggSenders, *e) && sKey != "" {
					kind = GroupSender
					key = "sender\x00" + e.AccountID + "\x00" + sKey
				}
			}
			if kind == GroupNone && groupThread && i < len(threadKeys) && threadKeys[i] != "" {
				kind = GroupThread
				key = threadKeys[i]
			}

			if idx, ok := groupIdx[key]; ok {
				groups[idx].Messages = append(groups[idx].Messages, *e)
			} else {
				groupIdx[key] = len(groups)
				groups = append(groups, MessageGroup{
					Key:       key,
					Kind:      kind,
					SenderKey: sKey,
					Messages:  []mail.Message{*e},
				})
			}
		}

		for i := range groups {
			g := &groups[i]
			if len(g.Messages) > 1 {
				slices.SortFunc(g.Messages, func(a, b mail.Message) int {
					if a.Date.After(b.Date) {
						return -1
					}
					if b.Date.After(a.Date) {
						return 1
					}
					return strings.Compare(b.ID, a.ID)
				})
			} else {
				g.Kind = GroupNone
			}
			lead := g.Messages[0]
			anyUnread := false
			anyAttach := false
			anyStar := false
			for _, msg := range g.Messages {
				if msg.Unread {
					anyUnread = true
				}
				if msg.HasAttach {
					anyAttach = true
				}
				if msg.Starred {
					anyStar = true
				}
			}
			lead.Unread = anyUnread
			lead.HasAttach = anyAttach
			lead.Starred = anyStar

			g.Lead = lead
			g.LeadID = lead.ID
			g.AccountID = lead.AccountID
			g.AccountLabel = lead.AccountLabel
			g.AccountColorHex = lead.AccountColorHex
			g.SenderName = lead.FromName
			g.SenderEmail = lead.FromEmail
			switch g.Kind {
			case GroupSender:
				name := strings.TrimSpace(lead.FromName)
				if name == "" {
					name = strings.TrimSpace(lead.FromEmail)
				}
				g.Title = name + " 的所有邮件"
			case GroupThread:
				g.Title = displayThreadSubject(lead.Subject)
			default:
				g.Title = lead.Subject
			}
		}

		// 「稍后处理」视图默认按最近即将提醒的时间升序排列；其余视图按最新一封时间降序排列
		if scope == ScopeQuick && view == ViewSnoozed {
			slices.SortFunc(groups, func(a, b MessageGroup) int {
				if !a.Lead.SnoozedUntil.Equal(b.Lead.SnoozedUntil) {
					if a.Lead.SnoozedUntil.Before(b.Lead.SnoozedUntil) {
						return -1
					}
					return 1
				}
				return strings.Compare(a.LeadID, b.LeadID)
			})
		} else {
			slices.SortFunc(groups, func(a, b MessageGroup) int {
				if a.Lead.Date.After(b.Lead.Date) {
					return -1
				}
				if b.Lead.Date.After(a.Lead.Date) {
					return 1
				}
				return strings.Compare(b.LeadID, a.LeadID)
			})
		}

		switch sortMode {
		case "oldest":
			for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
				groups[i], groups[j] = groups[j], groups[i]
			}
		case "unread":
			ordered := make([]MessageGroup, 0, len(groups))
			for _, g := range groups {
				if g.Lead.Unread {
					ordered = append(ordered, g)
				}
			}
			for _, g := range groups {
				if !g.Lead.Unread {
					ordered = append(ordered, g)
				}
			}
			groups = ordered
		}
		return groups
	}, nil)

	m.filteredGroupByLead = myui.NewMemoFunc(func() map[string]MessageGroup {
		groups := m.filteredGroups.Get()
		idx := make(map[string]MessageGroup, len(groups))
		for i := range groups {
			idx[groups[i].LeadID] = groups[i]
		}
		return idx
	}, nil)

	m.filteredMessages = myui.NewMemoFunc(func() []mail.Message {
		groups := m.filteredGroups.Get()
		out := make([]mail.Message, len(groups))
		for i := range groups {
			out[i] = groups[i].Lead
		}
		return out
	}, nil)

	// 虚拟滚动列表键值序列：仅在列表成员增删或排序变化时触发重排，单封标已读/标星不重建行节点
	m.filteredIDs = myui.NewMemoFunc(func() []string {
		list := m.filteredMessages.Get()
		ids := make([]string, len(list))
		for i := range list {
			ids[i] = list[i].ID
		}
		return ids
	}, slices.Equal)

	// 供可视区邮件行按 ID O(1) 订阅单封邮件最新状态
	m.filteredByID = myui.NewMemoFunc(func() map[string]mail.Message {
		list := m.filteredMessages.Get()
		idx := make(map[string]mail.Message, len(list))
		for i := range list {
			idx[list[i].ID] = list[i]
		}
		return idx
	}, nil)

	m.selectedGroup = myui.NewMemoFunc(func() *MessageGroup {
		id := m.selectedID.Get()
		groups := m.filteredGroups.Get()
		if id != "" {
			// O(1) 优先直接命中 LeadID 哈希索引
			if g, ok := m.filteredGroupByLead.Get()[id]; ok {
				return &g
			}
			for i := range groups {
				if len(groups[i].Messages) <= 1 {
					continue
				}
				for j := range groups[i].Messages {
					if groups[i].Messages[j].ID == id {
						cp := groups[i]
						return &cp
					}
				}
			}
			// O(1) 查全量邮件索引兜底（如弹窗通知跳转到当前过滤视图外的邮件）
			if idx, ok := m.messageIdxByID.Get()[id]; ok {
				msgs := m.messages.Get()
				if idx >= 0 && idx < len(msgs) {
					e := msgs[idx]
					g := MessageGroup{
						Key:             "single\x00" + e.ID,
						Kind:            GroupNone,
						LeadID:          e.ID,
						Lead:            e,
						Title:           e.Subject,
						AccountID:       e.AccountID,
						AccountLabel:    e.AccountLabel,
						AccountColorHex: e.AccountColorHex,
						SenderKey:       senderAggregateKey(e.FromName, e.FromEmail),
						SenderName:      e.FromName,
						SenderEmail:     e.FromEmail,
						Messages:        []mail.Message{e},
					}
					return &g
				}
			}
		}
		if len(groups) > 0 {
			cp := groups[0]
			return &cp
		}
		return nil
	}, nil)

	m.expandedReaderID = myui.NewMemo(func() string {
		g := m.selectedGroup.Get()
		if g == nil || len(g.Messages) == 0 {
			return ""
		}
		if len(g.Messages) == 1 {
			return g.Messages[0].ID
		}
		active := m.activeReaderID.Get()
		if active == readerCollapsedSentinel {
			return ""
		}
		if active != "" {
			for _, msg := range g.Messages {
				if msg.ID == active {
					return active
				}
			}
		}
		return g.Messages[0].ID
	})

	m.selectedMessage = myui.NewMemo(func() *mail.Message {
		g := m.selectedGroup.Get()
		if g == nil || len(g.Messages) == 0 {
			return nil
		}
		if expID := m.expandedReaderID.Get(); expID != "" {
			for i := range g.Messages {
				if g.Messages[i].ID == expID {
					cp := g.Messages[i]
					return &cp
				}
			}
		}
		cp := g.Messages[0]
		return &cp
	})

	// 初始化独立通讯录派生索引，再融合持久化通讯录与历史邮件构建自动补全联系人库
	m.initContactMemos()
	m.knownContacts = myui.NewMemoFunc(m.buildKnownContacts, nil)

	// 联系人邮箱 -> 最佳显示名索引表（优先中文姓名，供列表与详情页实时解析；跳过多发件人共用地址）
	m.contactNameMap = myui.NewMemoFunc(func() map[string]string {
		contacts := m.knownContacts.Get()
		idx := make(map[string]string, len(contacts))
		for _, c := range contacts {
			if c.Email != "" && c.Name != "" && (!c.Ambiguous || c.Manual) {
				idx[strings.ToLower(c.Email)] = c.Name
			}
		}
		return idx
	}, nil)
}

// stripThreadSubjectPrefixes 剥离中英文回复与转发前缀，保留原始大小写用于阅读区标题展示。
func stripThreadSubjectPrefixes(sub string) string {
	txt := strings.TrimSpace(sub)
	prefixes := []string{"re:", "re：", "fwd:", "fwd：", "fw:", "fw：", "回复:", "回复：", "转发:", "转发：", "答复:", "答复："}
	for {
		lower := strings.ToLower(txt)
		trimmed := false
		for _, p := range prefixes {
			if strings.HasPrefix(lower, p) {
				txt = strings.TrimSpace(txt[len(p):])
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	return txt
}

// displayThreadSubject 返回剥离回复前缀后的可读会话标题，空主题时回退原文。
func displayThreadSubject(sub string) string {
	if clean := stripThreadSubjectPrefixes(sub); clean != "" {
		return clean
	}
	return strings.TrimSpace(sub)
}

// normalizeThreadSubject 剥离中英文回复与转发前缀并转小写，用于按主题聚合往来会话。
func normalizeThreadSubject(sub string) string {
	return strings.ToLower(stripThreadSubjectPrefixes(sub))
}

// senderAggregateKey 生成稳定的发件人聚合键（优先规范小写邮箱，无邮箱时回退发件人显示名）。
func senderAggregateKey(fromName, fromEmail string) string {
	email := strings.ToLower(strings.TrimSpace(extractEmailAddr(fromEmail)))
	if email != "" && strings.Contains(email, "@") {
		return email
	}
	return strings.ToLower(strings.TrimSpace(fromName))
}

// isSenderAggregated 判断指定邮件的发件人是否处于聚合列表（兼容早期仅存显示名的配置）。
func isSenderAggregated(agg map[string]bool, msg mail.Message) bool {
	if len(agg) == 0 {
		return false
	}
	if key := senderAggregateKey(msg.FromName, msg.FromEmail); key != "" && agg[key] {
		return true
	}
	rawName := strings.TrimSpace(msg.FromName)
	if rawName != "" {
		if agg[rawName] || agg[strings.ToLower(rawName)] {
			return true
		}
	}
	return false
}

// formatGroupCountBadge 将聚合封数格式化为紧凑角标（超过 99 封显示 99+）。
func formatGroupCountBadge(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

// formatGroupMessageTime 将邮件时间格式化为阅读区折叠行使用的统一时间戳（YYYY/MM/DD HH:MM）。
func formatGroupMessageTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006/01/02 15:04")
}

func markUniqueMsg(seen map[string]bool, e mail.Message) bool {
	key := e.AccountID + "\x00" + e.MessageID
	if e.MessageID == "" {
		key = e.ID
	}
	if seen[key] {
		return false
	}
	seen[key] = true
	return true
}

func matchAccountFolder(e mail.Message, folderID string, folderRole mail.FolderRole) bool {
	if folderRole == mail.RoleTrash {
		if e.Deleted || e.FolderRole == mail.RoleTrash || slices.Contains(e.FolderIDs, folderID) {
			return true
		}
	} else {
		// 非废纸篓目录严格排除已移入废纸篓的邮件，防止删除后残留在原收件箱/自定义目录中
		if e.Deleted {
			return false
		}
		if slices.Contains(e.FolderIDs, folderID) {
			return true
		}
	}
	// 演示数据无 FolderIDs 时按角色匹配
	if e.Provider == mail.ProviderDemo {
		switch folderID {
		case "INBOX":
			return matchQuickView(e, ViewAllInbox)
		case "STARRED":
			return matchQuickView(e, ViewFlagged)
		case "SENT":
			return matchQuickView(e, ViewSent)
		case "DRAFT":
			return matchQuickView(e, ViewDrafts)
		case "TRASH":
			return matchQuickView(e, ViewTrash)
		}
	}
	return false
}

func matchQuickView(e mail.Message, v QuickViewID) bool {
	switch v {
	case ViewArchive:
		return e.Archived && !e.Deleted
	case ViewTrash:
		return e.Deleted || e.FolderRole == mail.RoleTrash
	case ViewDrafts:
		return !e.Deleted && e.FolderRole == mail.RoleDrafts
	case ViewSent:
		return !e.Deleted && e.FolderRole == mail.RoleSent
	case ViewSnoozed:
		return !e.Deleted && !e.SnoozedUntil.IsZero()
	case ViewAllUnread:
		return !e.Archived && !e.Deleted && e.Unread &&
			e.SnoozedUntil.IsZero() &&
			e.FolderRole != mail.RoleSpam &&
			e.FolderRole != mail.RoleTrash &&
			e.FolderRole != mail.RoleSent &&
			e.FolderRole != mail.RoleDrafts
	case ViewFlagged:
		return !e.Deleted && e.Starred
	default: // ViewAllInbox
		return !e.Archived && !e.Deleted && e.SnoozedUntil.IsZero() && e.FolderRole == mail.RoleInbox
	}
}

func (m *MailModel) currentPaneTitle() string {
	if m.activeScope.Get() == ScopeAccountFolder {
		txt := strings.TrimSpace(m.activeFolderTxt.Get())
		if txt != "" {
			accts := m.accounts.Get()
			if len(accts) > 1 {
				activeID := m.activeAccountID.Get()
				for _, a := range accts {
					if a.ID == activeID {
						lbl := a.Label
						if lbl == "" {
							lbl = a.DisplayName
						}
						if lbl != "" {
							return lbl + " · " + txt
						}
						break
					}
				}
			}
			return txt
		}
	}
	switch m.activeView.Get() {
	case ViewAllUnread:
		return "所有未读"
	case ViewFlagged:
		return "红旗邮件"
	case ViewSnoozed:
		return "稍后处理"
	case ViewDrafts:
		return "草稿箱"
	case ViewSent:
		return "已发送"
	case ViewArchive:
		return "归档"
	case ViewTrash:
		return "已删除"
	default:
		return "所有收件箱"
	}
}

// dispatch 确保所有跨 goroutine 的信号修改一律经 win.Update 批处理提交到主线程。
func (m *MailModel) dispatch(fn func()) {
	if m.dispatchFn != nil {
		m.dispatchFn(fn)
		return
	}
	if m.win != nil {
		m.win.Update(fn)
		return
	}
	fn()
}

func (m *MailModel) Notify(title string) {
	m.NotifyWithAction(title, "", nil)
}

func (m *MailModel) NotifyWithAction(title, action string, onAction func()) {
	prev := m.toastSig.Peek()
	m.toastSig.Set(toastEvent{
		seq: prev.seq + 1,
		toast: &myui.Toast{
			Title:    title,
			Action:   action,
			OnAction: onAction,
			Timeout:  3400 * time.Millisecond,
		},
	})
}

func (m *MailModel) SavePrefs() {
	m.refreshBgSnapshot()
	if m.engine == nil {
		return
	}
	mode := m.themeMode.Peek()
	if mode != "light" && mode != "dark" && mode != "system" {
		mode = "system"
	}
	density := m.listDensity.Peek()
	if density != "comfortable" && density != "compact" {
		density = "comfortable"
	}
	m.winGeomMu.Lock()
	ww, wh, wx, wy, wHasPos, wMaxed := m.winWidth, m.winHeight, m.winX, m.winY, m.winHasPos, m.winMaxed
	m.winGeomMu.Unlock()

	proxyMode, proxyAddr, proxyUser, proxyBypass := m.proxyPrefsFields()
	savedAIProv, savedAIURL, savedAIMod, savedAICfgs := m.snapshotSavedAIConfig()

	_ = m.engine.Store().SavePrefs(store.Prefs{
		ThemeMode:           mode,
		UIStyle:             store.NormalizeUIStyle(m.uiStyle.Peek()),
		SidebarCollapsed:    m.sidebarCollapsed.Peek(),
		SidebarWidth:        m.sidebarWidth.Peek(),
		ListWidth:           m.listWidth.Peek(),
		AggregatedSenders:   m.aggregatedSenders.Peek(),
		FolderOrders:        cloneFolderOrders(m.folderOrders.Peek()),
		AutoSyncMinutes:     m.autoSyncMinutes.Peek(),
		SyncLimit:           m.syncLimit.Peek(),
		PreferPlainText:     m.preferPlainText.Peek(),
		ListDensity:         density,
		HideListAvatars:     !m.showListAvatars.Peek(),
		ListServiceIcons:    m.listServiceIcons.Peek(),
		HideDockIcon:        m.hideDockIcon.Peek(),
		GroupByThread:       m.groupByThread.Peek(),
		MarkReadOnOpen:      m.markReadOnOpen.Peek(),
		BlockRemoteImages:   m.blockRemoteImages.Peek(),
		IncludeQuoteOnReply: m.includeQuoteOnReply.Peek(),
		ConfirmBeforeSend:   m.confirmBeforeSend.Peek(),
		SignatureEnabled:    m.signatureEnabled.Peek(),
		SignatureText:       m.signatureText.Peek(),
		AccountSignatures:   m.cloneAccountSignatures(),
		AIProvider:          savedAIProv,
		AIBaseURL:           savedAIURL,
		AIModel:             savedAIMod,
		AIProviderConfigs:   savedAICfgs,
		AILanguage:          m.aiLanguage.Peek(),
		AIStyle:             m.aiStyle.Peek(),
		AIAutoSummary:       m.aiAutoSummary.Peek(),
		AICustomPrompt:      strings.TrimSpace(m.aiCustomPrompt.Peek()),
		WindowWidth:         ww,
		WindowHeight:        wh,
		WindowX:             wx,
		WindowY:             wy,
		WindowHasPos:        wHasPos,
		WindowMaximized:     wMaxed,
		UpdatePolicy:        normalizeUpdatePolicy(m.updatePolicy.Peek()),
		NotifyEnabled:       m.notifyEnabled.Peek(),
		NotifySystem:        m.notifySystem.Peek(),
		NotifyInAppPopup:    m.notifyInAppPopup.Peek(),
		NotifyPreview:       m.notifyPreview.Peek(),
		NotifySound:         m.notifySound.Peek(),
		ProxyMode:           proxyMode,
		ProxyAddress:        proxyAddr,
		ProxyUsername:       proxyUser,
		ProxyBypassDomestic: proxyBypass,
		CLIAccessMode:       store.NormalizeCLIAccessMode(m.cliAccessMode.Peek()),
		CLILinkPath:         strings.TrimSpace(m.cliLinkPath.Peek()),
	})
}

// SavedWindowBounds 返回上次持久化保存的主窗口大小、位置与最大化状态。
func (m *MailModel) SavedWindowBounds() (x, y, w, h int, hasPos, maximized bool) {
	m.winGeomMu.Lock()
	defer m.winGeomMu.Unlock()
	return m.winX, m.winY, m.winWidth, m.winHeight, m.winHasPos, m.winMaxed
}

// RecordWindowBounds 记录主窗口当前位置与尺寸；最大化时仅更新最大化标志并保留普通态几何尺寸。
func (m *MailModel) RecordWindowBounds(x, y, w, h int, maximized bool) {
	m.winGeomMu.Lock()
	defer m.winGeomMu.Unlock()
	m.winMaxed = maximized
	if !maximized && w >= 600 && h >= 400 {
		m.winX = x
		m.winY = y
		m.winWidth = w
		m.winHeight = h
		m.winHasPos = true
	}
}

// SetListDensity 设置邮件列表密度（"comfortable" | "compact"）并持久化。
func (m *MailModel) SetListDensity(density string) {
	if density != "comfortable" && density != "compact" {
		density = "comfortable"
	}
	m.listDensity.Set(density)
	m.SavePrefs()
}

// SetAutoSyncMinutes 设置自动同步频率（分钟；0 表示仅手动同步）并持久化。
func (m *MailModel) SetAutoSyncMinutes(mins int) {
	if mins < 0 {
		mins = 0
	}
	m.autoSyncMinutes.Set(mins)
	m.SavePrefs()
}

// SetGroupByThread 切换会话聚合开关并持久化。
func (m *MailModel) SetGroupByThread(enabled bool) {
	m.groupByThread.Set(enabled)
	m.SavePrefs()
	m.realignSelectionAfterGrouping(m.activeReaderID.Peek())
}

// SetMarkReadOnOpen 切换阅读时自动标为已读并持久化。
func (m *MailModel) SetMarkReadOnOpen(enabled bool) {
	m.markReadOnOpen.Set(enabled)
	m.SavePrefs()
}

// SetBlockRemoteImages 切换阻止加载远程图片开关并持久化。
func (m *MailModel) SetBlockRemoteImages(enabled bool) {
	m.blockRemoteImages.Set(enabled)
	m.SavePrefs()
}

// SetIncludeQuoteOnReply 切换回复时默认附带原文并持久化。
func (m *MailModel) SetIncludeQuoteOnReply(enabled bool) {
	m.includeQuoteOnReply.Set(enabled)
	m.SavePrefs()
}

// SetConfirmBeforeSend 切换发送前二次确认开关并持久化。
func (m *MailModel) SetConfirmBeforeSend(enabled bool) {
	m.confirmBeforeSend.Set(enabled)
	if !enabled {
		m.confirmSendPending.Set(false)
	}
	m.SavePrefs()
}

func (m *MailModel) cloneAccountSignatures() map[string]store.AccountSignature {
	cur := m.accountSignatures.Peek()
	out := make(map[string]store.AccountSignature, len(cur))
	for k, v := range cur {
		txt := strings.TrimSpace(v.Text)
		if txt == "" {
			continue
		}
		out[k] = store.AccountSignature{Enabled: v.Enabled, Text: txt}
	}
	return out
}

// resolveSignatureEditAccountID 返回当前设置页正在编辑签名的有效邮箱账号 ID。
func (m *MailModel) resolveSignatureEditAccountID() string {
	accts := m.accounts.Peek()
	if len(accts) == 0 {
		return ""
	}
	cur := strings.TrimSpace(m.sigEditAccountID.Peek())
	for _, a := range accts {
		if a.ID == cur {
			return cur
		}
	}
	return accts[0].ID
}

// AccountSignatureFor 读取指定邮箱账号的签名配置快照（供业务事件处理使用）。
func (m *MailModel) AccountSignatureFor(acctID string) (store.AccountSignature, bool) {
	if acctID == "" {
		return store.AccountSignature{}, false
	}
	cfg, ok := m.accountSignatures.Peek()[acctID]
	if !ok || strings.TrimSpace(cfg.Text) == "" {
		return store.AccountSignature{}, false
	}
	return cfg, true
}

// AccountSignatureGet 响应式读取指定邮箱账号的签名配置（供视图层订阅）。
func (m *MailModel) AccountSignatureGet(acctID string) (store.AccountSignature, bool) {
	if acctID == "" {
		return store.AccountSignature{}, false
	}
	cfg, ok := m.accountSignatures.Get()[acctID]
	if !ok || strings.TrimSpace(cfg.Text) == "" {
		return store.AccountSignature{}, false
	}
	return cfg, true
}

// SelectSignatureAccount 在「设置 → 撰写与签名」切换正在编辑的邮箱账号。
func (m *MailModel) SelectSignatureAccount(acctID string) {
	if acctID == "" {
		acctID = m.resolveSignatureEditAccountID()
	}
	m.sigEditAccountID.Set(acctID)
	cfg := m.accountSignatures.Peek()[acctID]
	m.signatureEnabled.Set(cfg.Enabled && strings.TrimSpace(cfg.Text) != "")
	m.signatureText.Set(cfg.Text)
}

// OpenSignatureSettings 打开「设置 → 撰写与签名」并自动聚焦指定邮箱账号。
func (m *MailModel) OpenSignatureSettings(acctID string) {
	m.SelectSignatureAccount(acctID)
	m.settingsTab.Set("compose")
	m.settingsOpen.Set(true)
}

// SetSignatureEnabled 切换当前编辑邮箱的「发邮件时默认开启签名」开关并持久化。
func (m *MailModel) SetSignatureEnabled(enabled bool) {
	acctID := m.resolveSignatureEditAccountID()
	m.signatureEnabled.Set(enabled)
	if acctID == "" {
		return
	}
	txt := strings.TrimSpace(m.signatureText.Peek())
	sigs := m.cloneAccountSignatures()
	if txt != "" {
		sigs[acctID] = store.AccountSignature{Enabled: enabled, Text: txt}
		m.accountSignatures.Set(sigs)
		m.SavePrefs()
	}
}

// SaveSignature 持久化当前编辑邮箱的独立签名：首次配置非空签名时自动默认开启。
func (m *MailModel) SaveSignature() {
	acctID := m.resolveSignatureEditAccountID()
	if acctID == "" {
		m.Notify("请先添加邮箱账号后再配置签名")
		return
	}
	txt := strings.TrimSpace(m.signatureText.Peek())
	sigs := m.cloneAccountSignatures()
	if txt == "" {
		delete(sigs, acctID)
		m.accountSignatures.Set(sigs)
		m.signatureEnabled.Set(false)
		m.signatureText.Set("")
		m.SavePrefs()
		m.flashActionState(m.sigSaveState, ActionSuccess, 1600*time.Millisecond)
		m.Notify("已清空该邮箱签名")
		return
	}

	prev, hadPrev := sigs[acctID]
	enabled := m.signatureEnabled.Peek()
	// 首次为该邮箱配置签名（或此前内容为空）时，自动默认开启，符合发邮件默认带签名预期
	if !hadPrev || strings.TrimSpace(prev.Text) == "" {
		enabled = true
	}
	m.signatureEnabled.Set(enabled)
	m.signatureText.Set(txt)
	sigs[acctID] = store.AccountSignature{Enabled: enabled, Text: txt}
	m.accountSignatures.Set(sigs)
	m.SavePrefs()
	m.flashActionState(m.sigSaveState, ActionSuccess, 1600*time.Millisecond)
	if enabled {
		m.Notify("已保存签名，该邮箱发邮件时将默认开启")
	} else {
		m.Notify("已保存该邮箱签名")
	}
}

// ClearSignature 清空当前编辑邮箱的签名配置并持久化。
func (m *MailModel) ClearSignature() {
	acctID := m.resolveSignatureEditAccountID()
	m.signatureText.Set("")
	m.signatureEnabled.Set(false)
	if acctID == "" {
		return
	}
	sigs := m.cloneAccountSignatures()
	delete(sigs, acctID)
	m.accountSignatures.Set(sigs)
	m.SavePrefs()
	m.Notify("已清空该邮箱签名")
}

func (m *MailModel) SetNotifyEnabled(v bool) {
	m.notifyEnabled.Set(v)
	m.SavePrefs()
}

func (m *MailModel) SetNotifySystem(v bool) {
	m.notifySystem.Set(v)
	m.SavePrefs()
}

func (m *MailModel) SetNotifyInAppPopup(v bool) {
	m.notifyInAppPopup.Set(v)
	m.SavePrefs()
}

func (m *MailModel) SetNotifyPreview(v bool) {
	m.notifyPreview.Set(v)
	m.SavePrefs()
}

func (m *MailModel) SetNotifySound(v bool) {
	m.notifySound.Set(v)
	m.SavePrefs()
}

// SendTestNotification 按当前通知配置发送一条测试提醒（支持系统桌面通知与应用内新邮件卡片）。
func (m *MailModel) SendTestNotification() {
	m.notifyTestErr.Set("")
	m.notifyTestMsg.Set("")

	if !m.notifyEnabled.Peek() {
		m.notifyTestErr.Set("新邮件通知总开关已关闭，请先开启后再测试")
		m.flashActionState(m.notifyTestState, ActionError, 2000*time.Millisecond)
		return
	}
	useSys := m.notifySystem.Peek()
	useInApp := m.notifyInAppPopup.Peek()
	if !useSys && !useInApp {
		m.notifyTestErr.Set("请至少开启「系统桌面通知」或「应用内新邮件弹窗」中的一项")
		m.flashActionState(m.notifyTestState, ActionError, 2000*time.Millisecond)
		return
	}

	previewOn := m.notifyPreview.Peek()
	silent := !m.notifySound.Peek()
	body := "这是一条来自 Plume 的测试通知，用于验证新邮件提醒与通知权限是否正常。"
	if !previewOn {
		body = "您收到 1 封新邮件（已开启隐私模式，隐藏正文预览）"
	}

	if useInApp {
		demoMsg := mail.Message{
			ID:        "test-notify-" + strconv.FormatInt(time.Now().UnixNano(), 10),
			FromName:  "Plume 通知测试",
			FromEmail: "notify@plume.local",
			Subject:   "新邮件提醒测试成功",
			Snippet:   body,
			Date:      time.Now(),
		}
		m.ShowNewMailPopup(mail.NewMailEvent{
			Account: mail.AccountConfig{
				Label:    "系统测试",
				Provider: mail.ProviderIMAP,
				ColorHex: "#18181B",
			},
			Messages: []mail.Message{demoMsg},
		})
	}

	if !useSys {
		m.flashTransientMessage(m.notifyTestMsg, "已弹出应用内测试通知卡片", 3200*time.Millisecond)
		m.flashActionState(m.notifyTestState, ActionSuccess, 1800*time.Millisecond)
		return
	}

	if !m.notifySysSupported.Peek() || m.win == nil {
		m.notifyTestErr.Set("当前运行环境暂不支持系统原生通知（已仅展示应用内提醒）")
		m.flashActionState(m.notifyTestState, ActionError, 2400*time.Millisecond)
		return
	}

	m.notifyTestState.Set(ActionPending)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:       "plume-test-notify-" + strconv.FormatInt(time.Now().UnixNano(), 10),
			Title:    "Plume · 测试通知",
			Subtitle: "新邮件提醒已生效",
			Body:     body,
			Silent:   silent,
			Group:    "plume-test",
		})
		n.OnClick(func() {
			n.Close()
		})
		err := n.ShowContext(ctx)
		m.dispatch(func() {
			if err != nil {
				m.notifyTestErr.Set("发送系统通知失败：" + err.Error() + "（请在系统「设置 → 通知 → Plume」确认已允许通知）")
				m.flashActionState(m.notifyTestState, ActionError, 2400*time.Millisecond)
				return
			}
			m.flashTransientMessage(m.notifyTestMsg, "测试通知已发送，请留意系统通知中心与应用内卡片", 3600*time.Millisecond)
			m.flashActionState(m.notifyTestState, ActionSuccess, 1800*time.Millisecond)
		})
	}()
}

// SetThemeMode 设置外观模式（"system" | "light" | "dark"）并立即应用与持久化。
func (m *MailModel) SetThemeMode(mode string) {
	if mode != "light" && mode != "dark" && mode != "system" {
		mode = "system"
	}
	m.themeMode.Set(mode)
	if m.onThemeModeChange != nil {
		m.onThemeModeChange(mode)
	} else {
		switch mode {
		case "dark":
			m.darkMode.Set(true)
		case "light":
			m.darkMode.Set(false)
		}
	}
	m.SavePrefs()
	m.syncMenu()
}

func (m *MailModel) syncMenu() {
	if m.onMenuSync != nil {
		m.onMenuSync()
	}
}

func (m *MailModel) ToggleDarkMode() {
	if m.darkMode.Peek() {
		m.SetThemeMode("light")
	} else {
		m.SetThemeMode("dark")
	}
}

// ToggleSidebarCollapsed 切换左侧边栏收起/展开状态并持久化到用户偏好。
func (m *MailModel) ToggleSidebarCollapsed() {
	m.sidebarCollapsed.Set(!m.sidebarCollapsed.Peek())
	m.SavePrefs()
}

// SetShowListAvatars 控制邮件列表是否显示发件人头像并持久化。
func (m *MailModel) SetShowListAvatars(v bool) {
	m.showListAvatars.Set(v)
	m.SavePrefs()
}

// SetHideDockIcon 控制 macOS 是否隐藏程序坞（Dock）图标并持久化。
func (m *MailModel) SetHideDockIcon(v bool) {
	if m.hideDockIcon.Peek() == v {
		return
	}
	m.hideDockIcon.Set(v)
	m.SavePrefs()
	if m.onHideDockIconChanged != nil {
		m.onHideDockIconChanged(v)
	}
	if v {
		m.Notify("已隐藏程序坞图标，可随时从顶部菜单栏打开主窗口")
	} else {
		m.Notify("已恢复显示程序坞图标")
	}
}

// IsSmartisan 响应式返回当前是否处于锤子 OS 轻拟物风格。
func (m *MailModel) IsSmartisan() bool {
	if m == nil || m.uiStyle == nil {
		return false
	}
	return store.NormalizeUIStyle(m.uiStyle.Get()) == store.UIStyleSmartisan
}

// IsSmartisanPeek 非响应式读取当前是否处于锤子 OS 轻拟物风格。
func (m *MailModel) IsSmartisanPeek() bool {
	if m == nil || m.uiStyle == nil {
		return false
	}
	return store.NormalizeUIStyle(m.uiStyle.Peek()) == store.UIStyleSmartisan
}

// SetUIStyle 切换界面风格（"smartisan" 拟物 / "classic" 简约）并立即持久化。
func (m *MailModel) SetUIStyle(style string) {
	next := store.NormalizeUIStyle(style)
	if m.uiStyle.Peek() == next {
		return
	}
	m.uiStyle.Set(next)
	if m.onUIStyleChange != nil {
		m.onUIStyleChange(next)
	}
	m.SavePrefs()
	m.syncMenu()
	if next == store.UIStyleSmartisan {
		m.Notify("已切换为锤子 OS 拟物风格")
	} else {
		m.Notify("已切换为经典简约风格")
	}
}

// ToggleUIStyle 在拟物与简约界面风格之间一键切换。
func (m *MailModel) ToggleUIStyle() {
	if m.IsSmartisanPeek() {
		m.SetUIStyle(store.UIStyleClassic)
	} else {
		m.SetUIStyle(store.UIStyleSmartisan)
	}
}

// AISummaryFor 查询指定邮件的真实 AI 摘要缓存（响应式追踪 aiSummaries 信号）。
// AISummaryFor 返回指定邮件的真实 AI 摘要缓存（兼容自然 Markdown 正文与旧版要点数组）。
func (m *MailModel) AISummaryFor(emailID string) (points []string, replies []string, hasReal bool) {
	summaries := m.aiSummaries.Get()
	if res, ok := summaries[emailID]; ok && (strings.TrimSpace(res.Summary) != "" || len(res.Points) > 0 || len(res.Replies) > 0) {
		return res.Points, res.Replies, true
	}
	return nil, nil, false
}

// AISummaryTextFor 返回用于原生 Markdown 渲染的自然摘要正文与建议回复。
func (m *MailModel) AISummaryTextFor(emailID string) (summary string, replies []string, hasReal bool) {
	summaries := m.aiSummaries.Get()
	if res, ok := summaries[emailID]; ok {
		txt := strings.TrimSpace(res.Summary)
		if txt == "" && len(res.Points) > 0 {
			txt = strings.Join(res.Points, "\n\n")
		}
		if txt != "" || len(res.Replies) > 0 {
			return txt, res.Replies, true
		}
	}
	return "", nil, false
}

// ToggleAISummary 切换 AI 摘要卡片；展开时自动回顶，已配置 AI 且未缓存时自动请求真实 LLM。
func (m *MailModel) ToggleAISummary() {
	next := !m.aiSummaryOpen.Peek()
	m.aiSummaryOpen.Set(next)
	if next {
		if m.readerScroll != nil {
			m.readerScroll.ScrollTo(0, 0)
		}
		if m.aiKeyConfigured.Peek() {
			if cur := m.selectedMessage.Peek(); cur != nil {
				if _, ok := m.aiSummaries.Peek()[cur.ID]; !ok {
					m.fetchAISummaryForSelected(false)
				}
			}
		}
	}
}

// RegenerateAISummary 强制重新生成当前选中邮件的真实 AI 摘要。
func (m *MailModel) RegenerateAISummary() {
	m.fetchAISummaryForSelected(true)
}

// OpenAISettings 打开设置弹窗并直接切到 AI 助手分类。
func (m *MailModel) OpenAISettings() {
	m.aiTestMsg.Set("")
	m.aiTestErr.Set("")
	if !m.aiKeyConfigured.Peek() {
		m.aiSettingsSubTab.Set("provider")
	}
	m.OpenSettingsTab("ai")
}

// SaveAICustomPrompt 持久化 AI 通用设置中的自定义补充指令。
func (m *MailModel) SaveAICustomPrompt() {
	m.aiCustomPrompt.Set(strings.TrimSpace(m.aiCustomPrompt.Peek()))
	m.SavePrefs()
	m.flashActionState(m.aiPromptSaveState, ActionSuccess, 1600*time.Millisecond)
	m.Notify("已保存补充指令")
}

func aiModelCacheKey(provider, baseURL string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + "|" + strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
}

func (m *MailModel) savedAIProviderConfig(provider string) (store.AIProviderConfig, bool) {
	m.aiCfgMu.Lock()
	defer m.aiCfgMu.Unlock()
	if m.aiProviderConfigs == nil {
		return store.AIProviderConfig{}, false
	}
	cfg, ok := m.aiProviderConfigs[provider]
	return cfg, ok
}

func (m *MailModel) setSavedAIConfig(provider, baseURL, model string) {
	m.aiCfgMu.Lock()
	defer m.aiCfgMu.Unlock()
	m.savedAIProvider = provider
	m.savedAIBaseURL = baseURL
	m.savedAIModel = model
	if m.aiProviderConfigs == nil {
		m.aiProviderConfigs = make(map[string]store.AIProviderConfig)
	}
	m.aiProviderConfigs[provider] = store.AIProviderConfig{
		BaseURL: baseURL,
		Model:   model,
	}
}

func (m *MailModel) snapshotSavedAIConfig() (provider, baseURL, model string, configs map[string]store.AIProviderConfig) {
	m.aiCfgMu.Lock()
	defer m.aiCfgMu.Unlock()
	provider = m.savedAIProvider
	baseURL = m.savedAIBaseURL
	model = m.savedAIModel
	if len(m.aiProviderConfigs) > 0 {
		configs = make(map[string]store.AIProviderConfig, len(m.aiProviderConfigs))
		for k, v := range m.aiProviderConfigs {
			configs[k] = v
		}
	}
	return provider, baseURL, model, configs
}

func (m *MailModel) cacheAIModels(provider, baseURL string, models []string) {
	key := aiModelCacheKey(provider, baseURL)
	m.aiCfgMu.Lock()
	defer m.aiCfgMu.Unlock()
	if m.aiFetchedModels == nil {
		m.aiFetchedModels = make(map[string][]string)
	}
	m.aiFetchedModels[key] = slices.Clone(models)
}

func (m *MailModel) cachedAIModels(provider, baseURL string) []string {
	key := aiModelCacheKey(provider, baseURL)
	m.aiCfgMu.Lock()
	defer m.aiCfgMu.Unlock()
	if m.aiFetchedModels == nil {
		return nil
	}
	return slices.Clone(m.aiFetchedModels[key])
}

// SelectAIProvider 切换 AI 供应商预设：优先恢复该供应商已保存的接口地址、模型与已拉取模型列表，未保存过再回退预设默认值，同时隔离旧供应商密钥状态。
func (m *MailModel) SelectAIProvider(id string) {
	preset := ai.PresetByID(id)
	if preset.ID == m.aiProvider.Peek() {
		return
	}
	saved, _ := m.savedAIProviderConfig(preset.ID)
	m.aiProvider.Set(preset.ID)
	var nextBaseURL string
	switch {
	case saved.BaseURL != "":
		nextBaseURL = saved.BaseURL
	case preset.BaseURL != "":
		nextBaseURL = preset.BaseURL
	default:
		nextBaseURL = ""
	}
	m.aiBaseURL.Set(nextBaseURL)

	switch {
	case saved.Model != "":
		m.aiModel.Set(saved.Model)
	case preset.DefaultModel != "":
		m.aiModel.Set(preset.DefaultModel)
	default:
		m.aiModel.Set("")
	}
	// 切换供应商后立即取消旧的拉取模型/连通性测试请求并递增代际，防止旧回调污染新供应商界面
	m.cancelAIProviderOps()
	m.aiModelsLoading.Set(false)
	m.aiTesting.Set(false)
	m.aiAPIKeyInput.Set("")
	m.aiShowAPIKey.Set(false)
	m.aiKeyRevealedOrigin = ""
	m.aiKeyRevealedValue = ""
	configured := isLocalAIBaseURL(nextBaseURL)
	if !configured && m.engine != nil && !m.isDemoMode.Peek() {
		configured = loadSavedAIKeyFor(m.engine.Store(), preset.ID, nextBaseURL, false) != ""
	}
	m.aiKeyConfigured.Set(configured)
	m.aiAvailableModels.Set(m.cachedAIModels(preset.ID, nextBaseURL))
	m.aiModelsErr.Set("")
	m.aiModelFilter.Set("")
	m.aiTestMsg.Set("")
	m.aiTestErr.Set("")
}

func (m *MailModel) cancelAIProviderOps() {
	m.aiOpMu.Lock()
	m.aiModelsSeq++
	if m.aiModelsCancel != nil {
		m.aiModelsCancel()
		m.aiModelsCancel = nil
	}
	m.aiTestSeq++
	if m.aiTestCancel != nil {
		m.aiTestCancel()
		m.aiTestCancel = nil
	}
	m.aiOpMu.Unlock()
}

// FetchAIModels 调用远端 /models 接口拉取当前供应商支持的对话模型清单。
func (m *MailModel) FetchAIModels() {
	cfg := ai.Config{
		Provider: m.aiProvider.Peek(),
		BaseURL:  strings.TrimSpace(m.aiBaseURL.Peek()),
		Model:    strings.TrimSpace(m.aiModel.Peek()),
	}
	apiKey := m.resolvedAIKey()
	if cfg.BaseURL == "" {
		m.aiModelsErr.Set("请先填写接口地址 Base URL")
		return
	}
	if apiKey == "" && !isLocalAIBaseURL(cfg.BaseURL) && ai.PresetByID(cfg.Provider).RequiresKey {
		m.aiModelsErr.Set("请先输入或保存 API Key 后再获取模型列表")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.aiOpMu.Lock()
	if m.aiModelsCancel != nil {
		m.aiModelsCancel()
	}
	m.aiModelsSeq++
	seq := m.aiModelsSeq
	m.aiModelsCancel = cancel
	m.aiOpMu.Unlock()

	m.aiModelsLoading.Set(true)
	m.aiModelsState.Set(ActionPending)
	m.aiModelsErr.Set("")
	go func() {
		defer cancel()
		models, err := ai.ListModels(ctx, cfg, apiKey)
		m.dispatch(func() {
			m.aiOpMu.Lock()
			stale := m.aiModelsSeq != seq
			if !stale {
				m.aiModelsCancel = nil
			}
			m.aiOpMu.Unlock()
			if stale {
				return
			}
			m.aiModelsLoading.Set(false)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				m.aiModelsErr.Set(err.Error())
				m.flashActionState(m.aiModelsState, ActionError, 2200*time.Millisecond)
				return
			}
			m.aiModelFilter.Set("")
			m.aiAvailableModels.Set(models)
			if len(models) == 0 {
				m.aiModelsErr.Set("接口未返回可用模型，请手动填写模型名称")
				m.flashActionState(m.aiModelsState, ActionError, 2200*time.Millisecond)
				return
			}
			m.cacheAIModels(cfg.Provider, cfg.BaseURL, models)
			m.flashTransientMessage(m.aiTestMsg, fmt.Sprintf("已获取 %d 个可用模型", len(models)), 3500*time.Millisecond)
			m.flashActionState(m.aiModelsState, ActionSuccess, 1800*time.Millisecond)
		})
	}()
}

// SetSyncLimit 设置单次默认同步封数（30 / 50 / 100 / 200）并持久化。
func (m *MailModel) SetSyncLimit(limit int) {
	if limit < 10 {
		limit = 30
	}
	if limit > 500 {
		limit = 500
	}
	m.syncLimit.Set(limit)
	if m.engine != nil {
		m.engine.SetDefaultSyncLimit(limit)
	}
	m.SavePrefs()
	m.Notify(fmt.Sprintf("已设置默认每次同步 %d 封邮件", limit))
}

// SaveAIConfig 持久化 AI 供应商与模型配置，并将新输入的 API Key 加密存入系统钥匙串。
func (m *MailModel) SaveAIConfig() {
	baseURL := strings.TrimSpace(m.aiBaseURL.Peek())
	model := strings.TrimSpace(m.aiModel.Peek())
	provider := m.aiProvider.Peek()
	m.clearRevealedAIKeyIfStale(provider, baseURL)
	newKey := strings.TrimSpace(m.aiAPIKeyInput.Peek())
	// 若输入框仅包含点击眼睛回填的同源已保存密钥，则视为未修改，避免误覆盖
	if newKey != "" && m.aiKeyRevealedOrigin == aiKeySecretName(provider, baseURL) && newKey == m.aiKeyRevealedValue {
		newKey = ""
	}

	m.aiBaseURL.Set(baseURL)
	m.aiModel.Set(model)
	m.aiTestMsg.Set("")
	m.aiTestErr.Set("")

	if baseURL == "" || model == "" {
		m.aiTestErr.Set("请填写完整的接口地址和模型名称")
		return
	}

	keyName := aiKeySecretName(provider, baseURL)
	if newKey != "" {
		if m.engine != nil && !m.isDemoMode.Peek() {
			if err := m.engine.Store().SetSecret(keyName, []byte(newKey)); err != nil {
				m.aiTestErr.Set("保存 API Key 失败：" + err.Error())
				return
			}
		}
		m.aiKeyConfigured.Set(true)
		m.aiAPIKeyInput.Set("")
		m.aiShowAPIKey.Set(false)
		m.aiKeyRevealedOrigin = ""
		m.aiKeyRevealedValue = ""
	} else if isLocalAIBaseURL(baseURL) {
		m.aiKeyConfigured.Set(true)
		m.clearAIKeyDraft()
	} else if m.engine != nil && !m.isDemoMode.Peek() {
		if loadSavedAIKeyFor(m.engine.Store(), provider, baseURL, false) != "" {
			m.aiKeyConfigured.Set(true)
		} else {
			m.aiKeyConfigured.Set(false)
		}
		m.clearAIKeyDraft()
	} else {
		m.aiKeyConfigured.Set(false)
		m.clearAIKeyDraft()
	}

	m.setSavedAIConfig(provider, baseURL, model)
	m.SavePrefs()
	m.flashTransientMessage(m.aiTestMsg, "已保存 AI 配置", 3000*time.Millisecond)
	m.flashActionState(m.aiSaveState, ActionSuccess, 1800*time.Millisecond)
	m.Notify("已保存 AI 配置")
}

// TestAIConnection 使用当前表单配置测试 AI 接口连通性并反馈结果。
func (m *MailModel) TestAIConnection() {
	savedProv, savedURL, savedMod, _ := m.snapshotSavedAIConfig()
	prov := strings.TrimSpace(savedProv)
	baseURL := strings.TrimSpace(savedURL)
	model := strings.TrimSpace(savedMod)
	if prov == "" {
		prov = m.aiProvider.Peek()
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(m.aiBaseURL.Peek())
	}
	if model == "" {
		model = strings.TrimSpace(m.aiModel.Peek())
	}
	cfg := ai.Config{
		Provider:     prov,
		BaseURL:      baseURL,
		Model:        model,
		Language:     m.aiLanguage.Peek(),
		Style:        m.aiStyle.Peek(),
		CustomPrompt: strings.TrimSpace(m.aiCustomPrompt.Peek()),
	}
	apiKey := m.resolvedSavedAIKeyFor(cfg.Provider, cfg.BaseURL)

	if cfg.BaseURL == "" || cfg.Model == "" {
		m.aiTestErr.Set("请填写完整的接口地址和模型名称")
		m.aiTestMsg.Set("")
		return
	}
	if apiKey == "" && !isLocalAIBaseURL(cfg.BaseURL) {
		m.aiTestErr.Set("请先输入 API Key")
		m.aiTestMsg.Set("")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.aiOpMu.Lock()
	if m.aiTestCancel != nil {
		m.aiTestCancel()
	}
	m.aiTestSeq++
	seq := m.aiTestSeq
	m.aiTestCancel = cancel
	m.aiOpMu.Unlock()

	m.aiTesting.Set(true)
	m.aiTestState.Set(ActionPending)
	m.aiTestMsg.Set("")
	m.aiTestErr.Set("")

	go func() {
		defer cancel()
		latency, err := ai.TestConnectionWithLatency(ctx, cfg, apiKey)
		m.dispatch(func() {
			m.aiOpMu.Lock()
			stale := m.aiTestSeq != seq
			if !stale {
				m.aiTestCancel = nil
			}
			m.aiOpMu.Unlock()
			if stale {
				return
			}
			m.aiTesting.Set(false)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				m.aiTestErr.Set(err.Error())
				m.flashActionState(m.aiTestState, ActionError, 2400*time.Millisecond)
				return
			}
			m.flashTransientMessage(m.aiTestMsg, fmt.Sprintf("连接成功 · %d ms · %s", latency.Milliseconds(), cfg.Model), 4000*time.Millisecond)
			m.flashActionState(m.aiTestState, ActionSuccess, 2000*time.Millisecond)
		})
	}()
}

func (m *MailModel) fetchAISummaryForSelected(force bool) {
	cur := m.selectedMessage.Peek()
	if cur == nil {
		return
	}
	if !force {
		if _, ok := m.aiSummaries.Peek()[cur.ID]; ok {
			return
		}
	}
	savedProv, savedURL, savedMod, _ := m.snapshotSavedAIConfig()
	prov := strings.TrimSpace(savedProv)
	baseURL := strings.TrimSpace(savedURL)
	model := strings.TrimSpace(savedMod)
	if prov == "" {
		prov = m.aiProvider.Peek()
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(m.aiBaseURL.Peek())
	}
	if model == "" {
		model = strings.TrimSpace(m.aiModel.Peek())
	}
	cfg := ai.Config{
		Provider:     prov,
		BaseURL:      baseURL,
		Model:        model,
		Language:     m.aiLanguage.Peek(),
		Style:        m.aiStyle.Peek(),
		CustomPrompt: strings.TrimSpace(m.aiCustomPrompt.Peek()),
	}
	apiKey := m.resolvedSavedAIKeyFor(cfg.Provider, cfg.BaseURL)
	if apiKey == "" && !isLocalAIBaseURL(cfg.BaseURL) {
		m.aiSummaryErr.Set("请先在设置中配置 AI API Key")
		return
	}

	body := strings.TrimSpace(m.ResolveMessageText(*cur))
	if body == "" && cur.HasHTML() {
		if rawHTML := m.ResolveMessageHTMLForRender(*cur); rawHTML != "" {
			body = mail.HTMLToPlainText(rawHTML)
		}
	}
	if body == "" {
		body = cur.Snippet
	}
	emailID := cur.ID
	subject := cur.Subject
	from := strings.TrimSpace(cur.FromName)
	if cur.FromEmail != "" {
		if from != "" {
			from = from + " <" + cur.FromEmail + ">"
		} else {
			from = cur.FromEmail
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	m.aiOpMu.Lock()
	if m.aiSummaryCancel != nil {
		m.aiSummaryCancel()
	}
	m.aiSummarySeq++
	seq := m.aiSummarySeq
	m.aiSummaryCancel = cancel
	m.aiOpMu.Unlock()

	m.aiSummaryLoading.Set(true)
	m.aiSummaryErr.Set("")

	go func() {
		defer cancel()
		res, err := ai.SummarizeEmail(ctx, cfg, apiKey, subject, from, body)
		m.dispatch(func() {
			m.aiOpMu.Lock()
			stale := m.aiSummarySeq != seq
			if !stale {
				m.aiSummaryCancel = nil
			}
			m.aiOpMu.Unlock()
			if stale {
				return
			}
			m.aiSummaryLoading.Set(false)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				m.aiSummaryErr.Set(err.Error())
				return
			}
			if res == nil {
				m.aiSummaryErr.Set("未返回有效摘要结果")
				return
			}
			m.putAISummaryCache(emailID, *res)
			m.aiSummaryErr.Set("")
		})
	}()
}

// clearRevealedAIKeyIfStale 检测用户修改 Base URL 后输入框中是否仍残留上一来源通过“显示密钥”自动回填的明文，若是则立即清除防止跨来源泄露。
func (m *MailModel) clearRevealedAIKeyIfStale(provider, baseURL string) {
	if m.aiKeyRevealedOrigin == "" {
		return
	}
	curOrigin := aiKeySecretName(provider, baseURL)
	if curOrigin == m.aiKeyRevealedOrigin {
		return
	}
	if strings.TrimSpace(m.aiAPIKeyInput.Peek()) == m.aiKeyRevealedValue {
		m.aiAPIKeyInput.Set("")
	}
	m.aiShowAPIKey.Set(false)
	m.aiKeyRevealedOrigin = ""
	m.aiKeyRevealedValue = ""
}

// clearAIKeyDraft 收起 API Key 明文展示并清空临时输入草稿，防止离开设置后明文滞留内存或跨来源串用。
func (m *MailModel) clearAIKeyDraft() {
	m.aiShowAPIKey.Set(false)
	if m.aiAPIKeyInput.Peek() != "" {
		m.aiAPIKeyInput.Set("")
	}
	m.aiKeyRevealedOrigin = ""
	m.aiKeyRevealedValue = ""
}

// ToggleAIShowAPIKey 切换 API Key 明文/密文显示；
// 若输入框为空但系统钥匙串已保存密钥，展开查看时自动回填展示，收起且未改动时恢复留空态。
func (m *MailModel) ToggleAIShowAPIKey() {
	provider := m.aiProvider.Peek()
	baseURL := strings.TrimSpace(m.aiBaseURL.Peek())
	m.clearRevealedAIKeyIfStale(provider, baseURL)

	next := !m.aiShowAPIKey.Peek()
	if next {
		if strings.TrimSpace(m.aiAPIKeyInput.Peek()) == "" {
			if saved := m.resolvedAIKey(); saved != "" {
				m.aiAPIKeyInput.Set(saved)
				m.aiKeyRevealedOrigin = aiKeySecretName(provider, baseURL)
				m.aiKeyRevealedValue = saved
			}
		}
		m.aiShowAPIKey.Set(true)
		return
	}
	m.aiShowAPIKey.Set(false)
	if m.aiKeyRevealedValue != "" && strings.TrimSpace(m.aiAPIKeyInput.Peek()) == m.aiKeyRevealedValue {
		m.aiAPIKeyInput.Set("")
		m.aiKeyRevealedOrigin = ""
		m.aiKeyRevealedValue = ""
		return
	}
	if m.engine != nil && !m.isDemoMode.Peek() {
		saved := loadSavedAIKeyFor(m.engine.Store(), provider, baseURL, false)
		if saved != "" && strings.TrimSpace(m.aiAPIKeyInput.Peek()) == saved {
			m.aiAPIKeyInput.Set("")
		}
	}
	m.aiKeyRevealedOrigin = ""
	m.aiKeyRevealedValue = ""
}

// aiKeySecretName 将 AI API Key 按供应商与标准化服务来源（scheme://host）隔离存储，
// 防止切换供应商或修改自定义 Base URL 后将旧密钥发送给新服务。
func aiKeySecretName(provider, baseURL string) string {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = "custom"
	}
	trimmed := strings.TrimSpace(baseURL)
	if u, err := url.Parse(trimmed); err == nil && u.Scheme != "" && u.Host != "" {
		origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		return "ai-api-key:" + prov + ":" + origin
	}
	sum := sha1.Sum([]byte(strings.ToLower(trimmed)))
	return "ai-api-key:" + prov + ":" + hex.EncodeToString(sum[:8])
}

// loadSavedAIKeyFor 读取当前供应商与服务来源专属的已保存 API Key；
// 仅在启动初始化（migrateLegacy=true）且专属键尚不存在时，将历史全局 ai-api-key 一次性迁移至当前来源专属键。
func loadSavedAIKeyFor(st *store.Store, provider, baseURL string, migrateLegacy bool) string {
	if st == nil {
		return ""
	}
	keyName := aiKeySecretName(provider, baseURL)
	if raw, err := st.GetSecret(keyName); err == nil {
		if v := strings.TrimSpace(string(raw)); v != "" {
			return v
		}
	}
	if !migrateLegacy {
		return ""
	}
	if raw, err := st.GetSecret("ai-api-key"); err == nil {
		if v := strings.TrimSpace(string(raw)); v != "" {
			if err := st.SetSecret(keyName, []byte(v)); err == nil {
				_ = st.DeleteSecret("ai-api-key")
			}
			return v
		}
	}
	return ""
}

func (m *MailModel) resolvedAIKey() string {
	provider := m.aiProvider.Peek()
	baseURL := strings.TrimSpace(m.aiBaseURL.Peek())
	m.clearRevealedAIKeyIfStale(provider, baseURL)
	if typed := strings.TrimSpace(m.aiAPIKeyInput.Peek()); typed != "" {
		return typed
	}
	if m.engine != nil && !m.isDemoMode.Peek() {
		return loadSavedAIKeyFor(m.engine.Store(), provider, baseURL, false)
	}
	return ""
}

// resolvedSavedAIKeyFor 专用于后台邮件摘要，严格按已保存的供应商与来源读取密钥，不混用未保存表单草稿或跨来源明文。
func (m *MailModel) resolvedSavedAIKeyFor(provider, baseURL string) string {
	if m.engine != nil && !m.isDemoMode.Peek() {
		if saved := loadSavedAIKeyFor(m.engine.Store(), provider, baseURL, false); saved != "" {
			return saved
		}
	}
	// 仅当无已保存密钥且当前表单指向完全同一来源、非跨来源残留时兜底读取输入值（兼容内存/演示态单测）
	if aiKeySecretName(m.aiProvider.Peek(), m.aiBaseURL.Peek()) == aiKeySecretName(provider, baseURL) {
		m.clearRevealedAIKeyIfStale(provider, baseURL)
		return strings.TrimSpace(m.aiAPIKeyInput.Peek())
	}
	return ""
}

func isLocalAIBaseURL(raw string) bool {
	return ai.IsLocalOrPrivateURL(raw)
}

func (m *MailModel) SelectMessage(id string) {
	leadID := id
	for _, g := range m.filteredGroups.Peek() {
		if g.LeadID == id {
			break
		}
		matched := false
		for _, msg := range g.Messages {
			if msg.ID == id {
				leadID = g.LeadID
				matched = true
				break
			}
		}
		if matched {
			break
		}
	}

	changed := m.selectedID.Peek() != leadID || m.activeReaderID.Peek() != id
	if changed {
		// 切换邮件立即重置正文滚动条到顶部并重置占位高度，防止停留在上一封长邮件的底部空白区
		m.readerScroll.ScrollTo(0, 0)
		m.htmlBodyHeight.Set(540)
		m.aiSummaryErr.Set("")
	}
	m.ClearMultiSelection()
	m.selectionAnchorID = leadID
	m.selectedID.Set(leadID)
	m.activeReaderID.Set(id)

	// 先完成本地与引擎缓存的乐观已读标记（会话聚合含同会话未读成员，发件人聚合仅标记当前展开邮件与跨目录副本），
	// 再触发按需完整正文补拉，彻底避免补拉返回时把未读圆点回滚。
	if m.markReadOnOpen.Peek() {
		readTargets := m.markMessageAndPeersRead(id)
		if len(readTargets) > 0 {
			m.retainUnreadSticky(id, readTargets)
		}
		m.syncReadTargetsRemote(readTargets)
	}

	m.ensureFullBodyForID(id)

	if changed && m.aiKeyConfigured.Peek() {
		if m.aiAutoSummary.Peek() && !m.aiSummaryOpen.Peek() {
			m.aiSummaryOpen.Set(true)
		}
		if m.aiSummaryOpen.Peek() {
			if _, ok := m.aiSummaries.Peek()[id]; !ok {
				m.fetchAISummaryForSelected(false)
			}
		}
	}
}

// SelectReaderMessage 在聚合阅读区用手风琴方式展开或收起单封历史邮件。
func (m *MailModel) SelectReaderMessage(id string) {
	if id == "" {
		return
	}
	g := m.selectedGroup.Peek()
	if g != nil && len(g.Messages) > 1 && m.expandedReaderID.Peek() == id {
		m.activeReaderID.Set(readerCollapsedSentinel)
		return
	}

	m.htmlBodyHeight.Set(540)
	m.aiSummaryErr.Set("")
	m.activeReaderID.Set(id)

	if m.markReadOnOpen.Peek() {
		readTargets := m.markSingleMessageAndCopiesRead(id)
		if len(readTargets) > 0 {
			m.retainUnreadSticky(id, readTargets)
		}
		m.syncReadTargetsRemote(readTargets)
	}

	m.ensureFullBodyForID(id)

	if m.aiKeyConfigured.Peek() && m.aiSummaryOpen.Peek() {
		if _, ok := m.aiSummaries.Peek()[id]; !ok {
			m.fetchAISummaryForSelected(false)
		}
	}
}

func (m *MailModel) isUnreadFilteredViewPeek() bool {
	if m.filterOnlyUnread.Peek() {
		return true
	}
	return m.activeScope.Peek() == ScopeQuick && m.activeView.Peek() == ViewAllUnread
}

// retainUnreadSticky 在「所有未读」视图或「仅看未读」筛选下，将刚点开标为已读的邮件登记为本会话滞留，
// 让用户能安心在列表中读完并操作当前邮件，不至于一点开就从列表消失。
func (m *MailModel) retainUnreadSticky(primaryID string, readTargets []mail.Message) {
	if !m.isUnreadFilteredViewPeek() {
		return
	}
	prev := m.unreadStickyIDs.Peek()
	next := make(map[string]bool, len(prev)+len(readTargets)+1)
	for k, v := range prev {
		next[k] = v
	}
	changed := false
	if primaryID != "" && !next[primaryID] {
		next[primaryID] = true
		changed = true
	}
	for _, t := range readTargets {
		if t.ID != "" && !next[t.ID] {
			next[t.ID] = true
			changed = true
		}
	}
	if changed {
		m.unreadStickyIDs.Set(next)
	}
}

func (m *MailModel) clearUnreadSticky() {
	if len(m.unreadStickyIDs.Peek()) > 0 {
		m.unreadStickyIDs.Set(map[string]bool{})
	}
}

func (m *MailModel) removeUnreadSticky(ids map[string]bool) {
	if len(ids) == 0 {
		return
	}
	prev := m.unreadStickyIDs.Peek()
	if len(prev) == 0 {
		return
	}
	changed := false
	for id := range ids {
		if prev[id] {
			changed = true
			break
		}
	}
	if !changed {
		return
	}
	next := make(map[string]bool, len(prev))
	for k, v := range prev {
		if !ids[k] {
			next[k] = v
		}
	}
	m.unreadStickyIDs.Set(next)
}

func (m *MailModel) syncReadTargetsRemote(readTargets []mail.Message) {
	m.syncReadTargetsRemoteState(readTargets, true)
}

// syncReadTargetsRemoteState 按账号聚合远程标识并异步批量同步已读/未读状态至云端。
func (m *MailModel) syncReadTargetsRemoteState(targets []mail.Message, read bool) {
	if len(targets) == 0 || m.engine == nil {
		return
	}
	byAcct := make(map[string][]string)
	seen := make(map[string]bool, len(targets))
	for _, it := range targets {
		if it.Provider == mail.ProviderDemo || it.AccountID == "" || it.RemoteID == "" {
			continue
		}
		k := it.AccountID + "\x00" + it.RemoteID
		if seen[k] {
			continue
		}
		seen[k] = true
		byAcct[it.AccountID] = append(byAcct[it.AccountID], it.RemoteID)
	}
	if len(byAcct) == 0 {
		return
	}
	go func(groups map[string][]string, wantRead bool) {
		for acctID, rids := range groups {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			var err error
			if len(rids) == 1 {
				err = m.engine.SetRead(ctx, acctID, rids[0], wantRead)
			} else {
				err = m.engine.SetReadBatch(ctx, acctID, rids, wantRead)
			}
			cancel()
			if err != nil {
				log.Printf("[mail] 远端同步已读状态失败 (account=%s count=%d read=%v): %v", acctID, len(rids), wantRead, err)
			}
		}
	}(byAcct, read)
}

func (m *MailModel) setReadBatchLocalByAccount(targets []mail.Message, read bool) {
	if m.engine == nil || len(targets) == 0 {
		return
	}
	byAcct := make(map[string][]string)
	for _, it := range targets {
		if it.Provider == mail.ProviderDemo || it.AccountID == "" || it.RemoteID == "" {
			continue
		}
		byAcct[it.AccountID] = append(byAcct[it.AccountID], it.RemoteID)
	}
	for acctID, rids := range byAcct {
		m.engine.SetReadBatchLocal(acctID, rids, read)
	}
}

// markMessageAndPeersRead 立即把目标邮件及其跨目录同 MessageID 副本（开启会话聚合且非发件人聚合时含同会话未读邮件）
// 标记为已读，并同步落入引擎本地缓存，确保列表未读圆点与侧边栏未读数零延迟消除且不被后台刷新回滚。
func (m *MailModel) markMessageAndPeersRead(id string) []mail.Message {
	cur := m.messages.Peek()
	var primary *mail.Message
	for i := range cur {
		if cur[i].ID == id {
			cp := cur[i]
			primary = &cp
			break
		}
	}
	if primary == nil {
		return nil
	}

	// 按发件人聚合时，默认仅标记当前展开的那一封邮件，避免误标同发件人其余未阅读的历史通知
	senderGrouped := isSenderAggregated(m.aggregatedSenders.Peek(), *primary)
	groupThread := m.groupByThread.Peek() && !senderGrouped
	primaryMsgID := strings.TrimSpace(primary.MessageID)
	var threadPeers map[string]bool
	if groupThread {
		threadPeers = sameThreadPeerIDs(cur, id)
	}

	next := make([]mail.Message, len(cur))
	copy(next, cur)
	var changedTargets []mail.Message
	var delta folderCountDeltaTracker
	for i := range next {
		e := &next[i]
		if !e.Unread {
			continue
		}
		match := e.ID == id
		if !match && primaryMsgID != "" && e.AccountID == primary.AccountID && strings.TrimSpace(e.MessageID) == primaryMsgID {
			match = true
		}
		if !match && groupThread && threadPeers[e.ID] &&
			e.AccountID == primary.AccountID &&
			!e.Deleted && e.FolderRole != mail.RoleTrash && e.FolderRole != mail.RoleSpam {
			match = true
		}
		if match {
			before := *e
			e.Unread = false
			after := *e
			delta.recordTransition(&before, &after)
			changedTargets = append(changedTargets, after)
		}
	}
	if len(changedTargets) == 0 {
		return nil
	}

	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	if m.engine != nil {
		for _, t := range changedTargets {
			if t.Provider != mail.ProviderDemo {
				m.engine.SetReadLocal(t.AccountID, t.RemoteID, true)
			}
		}
	}
	return changedTargets
}

// markSingleMessageAndCopiesRead 仅将单封邮件及其跨目录同 MessageID 副本标为已读（用于手风琴逐封展开阅读）。
func (m *MailModel) markSingleMessageAndCopiesRead(id string) []mail.Message {
	cur := m.messages.Peek()
	var primary *mail.Message
	for i := range cur {
		if cur[i].ID == id {
			cp := cur[i]
			primary = &cp
			break
		}
	}
	if primary == nil {
		return nil
	}
	primaryMsgID := strings.TrimSpace(primary.MessageID)
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	var changedTargets []mail.Message
	var delta folderCountDeltaTracker
	for i := range next {
		e := &next[i]
		if !e.Unread {
			continue
		}
		match := e.ID == id
		if !match && primaryMsgID != "" && e.AccountID == primary.AccountID && strings.TrimSpace(e.MessageID) == primaryMsgID {
			match = true
		}
		if match {
			before := *e
			e.Unread = false
			after := *e
			delta.recordTransition(&before, &after)
			changedTargets = append(changedTargets, after)
		}
	}
	if len(changedTargets) == 0 {
		return nil
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	if m.engine != nil {
		for _, t := range changedTargets {
			if t.Provider != mail.ProviderDemo {
				m.engine.SetReadLocal(t.AccountID, t.RemoteID, true)
			}
		}
	}
	return changedTargets
}

// ensureFullBodyForID 在打开被 512 KiB 截断的大体积邮件（如含高清内嵌海报）时，
// 异步按 UID 补拉完整远端正文并自动触发阅读区重绘，后续直接命中本地完整缓存。
func (m *MailModel) ensureFullBodyForID(id string) {
	if m.engine == nil || id == "" || m.isDemoMode.Peek() {
		return
	}
	var target *mail.Message
	for _, msg := range m.messages.Peek() {
		if msg.ID == id {
			cp := msg
			target = &cp
			break
		}
	}
	if target == nil || !target.NeedsFullBody() {
		return
	}
	acctID, msgID := target.AccountID, target.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		_, updated, err := m.engine.EnsureFullMessage(ctx, acctID, msgID)
		if err != nil {
			log.Printf("[mail] 按需补拉完整正文失败 (%s): %s", msgID, applog.Sanitize(err.Error()))
			return
		}
		if updated {
			m.reloadFromEngine()
		}
	}()
}

// IsMultiSelectActive 返回当前是否处于多选模式（手动开启多选态或已勾选多封邮件）。
func (m *MailModel) IsMultiSelectActive() bool {
	return m.multiSelectMode.Peek() || len(m.selectedIDs.Peek()) > 1
}

// ToggleMultiSelectMode 一键切换列表多选模式，方便纯鼠标用户直接点击勾选邮件并同步预览。
func (m *MailModel) ToggleMultiSelectMode() {
	if m.IsMultiSelectActive() {
		m.ClearMultiSelection()
		return
	}
	m.multiSelectMode.Set(true)
}

// ClearMultiSelection 清空多选集合并退出多选模式（切换目录/视图、按 Esc 或点击取消时调用）。
func (m *MailModel) ClearMultiSelection() {
	if len(m.selectedIDs.Peek()) > 0 {
		m.selectedIDs.Set(map[string]bool{})
	}
	if m.multiSelectMode.Peek() {
		m.multiSelectMode.Set(false)
	}
}

// hasBlockingModalOpen 判断当前是否有模态弹窗打开，避免全局列表快捷键在弹窗内误触发。
func (m *MailModel) hasBlockingModalOpen() bool {
	return m.composeOpen.Peek() ||
		m.composeContactPickerOpen.Peek() ||
		m.settingsOpen.Peek() ||
		m.manageAccountsOpen.Peek() ||
		m.contactDialogOpen.Peek() ||
		m.folderDialogOpen.Peek() ||
		m.ruleDialogOpen.Peek() ||
		(m.contacts != nil && m.contacts.open.Peek()) ||
		(m.palette != nil && m.palette.Open.Peek())
}

// SelectAllFiltered 响应 Cmd+A（Windows 为 Ctrl+A）全选当前文件夹/视图下的全部邮件列表项。
func (m *MailModel) SelectAllFiltered() {
	if m.hasBlockingModalOpen() {
		return
	}
	list := m.filteredMessages.Peek()
	if len(list) == 0 {
		return
	}
	next := make(map[string]bool, len(list))
	for _, item := range list {
		next[item.ID] = true
	}
	m.multiSelectMode.Set(true)
	m.selectedIDs.Set(next)
	cur := m.selectedID.Peek()
	if cur == "" || !next[cur] {
		m.selectedID.Set(list[0].ID)
		m.selectionAnchorID = list[0].ID
	}
}

// ToggleSelectAllFiltered 供多选操作条按钮使用：若当前列表已全部勾选则清空勾选（保持多选态），否则全选当前列表。
func (m *MailModel) ToggleSelectAllFiltered() {
	list := m.filteredMessages.Peek()
	if len(list) == 0 {
		return
	}
	cur := m.selectedIDs.Peek()
	allSelected := len(cur) >= len(list)
	if allSelected {
		for _, item := range list {
			if !cur[item.ID] {
				allSelected = false
				break
			}
		}
	}
	if allSelected {
		m.selectedIDs.Set(map[string]bool{})
		return
	}
	next := make(map[string]bool, len(list))
	for _, item := range list {
		next[item.ID] = true
	}
	m.multiSelectMode.Set(true)
	m.selectedIDs.Set(next)
	if sel := m.selectedID.Peek(); sel == "" || !next[sel] {
		m.selectedID.Set(list[0].ID)
		m.selectionAnchorID = list[0].ID
	}
}

// previewMessageInPlace 在不退出多选模式的前提下，将右侧阅读区切换到指定邮件预览并按需补拉完整正文。
func (m *MailModel) previewMessageInPlace(id string) {
	if id == "" {
		return
	}
	m.selectionAnchorID = id
	if m.selectedID.Peek() != id {
		m.readerScroll.ScrollTo(0, 0)
		m.htmlBodyHeight.Set(540)
		m.selectedID.Set(id)
		m.activeReaderID.Set(id)
		m.ensureFullBodyForID(id)
	}
}

// ToggleSelectMessage 响应多选态下左键单击或普通态下 Cmd+点击（Windows 为 Ctrl+点击）：
// 切换该邮件勾选状态，并同步在右侧阅读区预览该邮件，且在多选态下保持多选不意外退出。
func (m *MailModel) ToggleSelectMessage(id string) {
	if id == "" {
		return
	}
	wasMultiMode := m.multiSelectMode.Peek()
	cur := m.selectedIDs.Peek()
	next := make(map[string]bool, len(cur)+2)
	for k, v := range cur {
		if v {
			next[k] = true
		}
	}
	// 非显式多选模式下首次通过 Cmd+点击进入多选时，将当前已选中的单封邮件一并纳入选集（符合 macOS Mail / Finder 习惯）
	if !wasMultiMode && len(next) == 0 {
		if prev := m.selectedID.Peek(); prev != "" && prev != id {
			next[prev] = true
		}
	}
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	// 始终同步在右侧阅读区预览刚刚点击的邮件，方便多选确认正文内容
	m.previewMessageInPlace(id)

	if len(next) > 1 {
		m.multiSelectMode.Set(true)
		m.selectedIDs.Set(next)
		return
	}
	if wasMultiMode {
		// 显式多选模式下允许勾选 0 或 1 封而不突然退出多选态，直至用户主动取消或完成批量操作
		m.selectedIDs.Set(next)
		return
	}
	// 非显式多选模式下取消到仅剩 <=1 封时自动退出多选栏
	var only string
	for k := range next {
		only = k
	}
	m.selectedIDs.Set(map[string]bool{})
	m.multiSelectMode.Set(false)
	if only != "" && m.selectedID.Peek() != only {
		m.previewMessageInPlace(only)
	}
}

// SelectMessageRange 响应 Shift+点击执行列表顺序区间多选（additive=true 时叠加已有选集）。
func (m *MailModel) SelectMessageRange(id string, additive bool) {
	if id == "" {
		return
	}
	list := m.filteredMessages.Peek()
	if len(list) == 0 {
		m.SelectMessage(id)
		return
	}
	anchor := m.selectionAnchorID
	if anchor == "" {
		anchor = m.selectedID.Peek()
	}
	anchorIdx, targetIdx := -1, -1
	for i, item := range list {
		if item.ID == anchor {
			anchorIdx = i
		}
		if item.ID == id {
			targetIdx = i
		}
	}
	if targetIdx < 0 {
		m.SelectMessage(id)
		return
	}
	if anchorIdx < 0 {
		m.SelectMessage(id)
		return
	}
	lo, hi := anchorIdx, targetIdx
	if lo > hi {
		lo, hi = hi, lo
	}
	next := make(map[string]bool, hi-lo+1)
	if additive {
		for k, v := range m.selectedIDs.Peek() {
			if v {
				next[k] = true
			}
		}
	}
	for i := lo; i <= hi; i++ {
		next[list[i].ID] = true
	}
	if len(next) <= 1 && !m.multiSelectMode.Peek() {
		m.selectedIDs.Set(map[string]bool{})
	} else {
		if len(next) > 1 {
			m.multiSelectMode.Set(true)
		}
		m.selectedIDs.Set(next)
	}
	if m.selectedID.Peek() != id {
		m.readerScroll.ScrollTo(0, 0)
		m.htmlBodyHeight.Set(540)
		m.selectedID.Set(id)
		m.ensureFullBodyForID(id)
	}
}

// expandLeadMessages 若指定邮件为当前列表某个聚合组（会话或发件人聚合）的领头行，
// 则展开为组内全部邮件；否则返回该单封邮件。
func (m *MailModel) expandLeadMessages(lead mail.Message) []mail.Message {
	if lead.ID == "" {
		return nil
	}
	if g, ok := m.filteredGroupByLead.Peek()[lead.ID]; ok && len(g.Messages) > 0 {
		out := make([]mail.Message, len(g.Messages))
		copy(out, g.Messages)
		return out
	}
	return []mail.Message{lead}
}

// TargetMessagesFor 返回当前操作实际作用的目标邮件列表：
// 若处于多选态且右键/操作命中的是已选行之一，则展开并汇总全部选中行（含聚合组内全部邮件）；
// 否则若命中聚合组领头行则展开整组全部邮件，普通单行返回单封邮件。
func (m *MailModel) TargetMessagesFor(primary mail.Message) []mail.Message {
	sel := m.selectedIDs.Peek()
	hasBatch := len(sel) > 1 || (m.multiSelectMode.Peek() && len(sel) > 0)
	inMultiSel := hasBatch && (primary.ID == "" || sel[primary.ID])
	if !inMultiSel && hasBatch && primary.ID != "" {
		// 兼容通过 SelectedBatchMessages()[0] 传入组内成员邮件的场景
		for leadID, g := range m.filteredGroupByLead.Peek() {
			if !sel[leadID] {
				continue
			}
			for _, gm := range g.Messages {
				if gm.ID == primary.ID {
					inMultiSel = true
					break
				}
			}
			if inMultiSel {
				break
			}
		}
	}
	if !inMultiSel {
		return m.expandLeadMessages(primary)
	}

	seen := make(map[string]bool, len(sel))
	out := make([]mail.Message, 0, len(sel))
	for _, msg := range m.filteredMessages.Peek() {
		if !sel[msg.ID] {
			continue
		}
		for _, expanded := range m.expandLeadMessages(msg) {
			if !seen[expanded.ID] {
				seen[expanded.ID] = true
				out = append(out, expanded)
			}
		}
	}
	if len(out) == 0 && primary.ID != "" {
		return m.expandLeadMessages(primary)
	}
	return out
}

// SelectedBatchMessages 返回当前多选态下的全部邮件列表（自动展开聚合组内所有邮件，供多选工具栏批量操作）。
func (m *MailModel) SelectedBatchMessages() []mail.Message {
	sel := m.selectedIDs.Peek()
	if len(sel) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(sel))
	out := make([]mail.Message, 0, len(sel))
	for _, msg := range m.filteredMessages.Peek() {
		if !sel[msg.ID] {
			continue
		}
		for _, expanded := range m.expandLeadMessages(msg) {
			if !seen[expanded.ID] {
				seen[expanded.ID] = true
				out = append(out, expanded)
			}
		}
	}
	return out
}

// SelectAdjacentMessage 支持键盘 J/K 快速上下切换邮件。
func (m *MailModel) SelectAdjacentMessage(delta int) {
	list := m.filteredMessages.Peek()
	if len(list) == 0 {
		return
	}
	cur := m.selectedID.Peek()
	idx := 0
	for i, e := range list {
		if e.ID == cur {
			idx = i
			break
		}
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(list) {
		next = len(list) - 1
	}
	m.SelectMessage(list[next].ID)
	m.scrollListToMessage(m.selectedID.Peek(), listScrollModeReveal)
}

func quickViewFolderRole(v QuickViewID) mail.FolderRole {
	switch v {
	case ViewSent:
		return mail.RoleSent
	case ViewDrafts:
		return mail.RoleDrafts
	case ViewFlagged:
		return mail.RoleStarred
	case ViewArchive:
		return mail.RoleArchive
	case ViewTrash:
		return mail.RoleTrash
	default:
		return ""
	}
}

func (m *MailModel) beginSyncOp() {
	if m.syncOpCount.Add(1) == 1 {
		m.dispatch(func() {
			m.syncing.Set(true)
			m.refreshBgSnapshot()
			m.syncStatus.Set("同步中…")
		})
	}
}

func (m *MailModel) endSyncOp(success bool) {
	if m.syncOpCount.Add(-1) <= 0 {
		m.syncOpCount.Store(0)
		m.dispatch(func() {
			m.syncing.Set(false)
			m.refreshBgSnapshot()
			m.syncCurrentFolderPageState()
			if success {
				m.syncStatus.Set(time.Now().Format("15:04"))
			} else {
				m.syncStatus.Set("")
			}
		})
	} else {
		m.dispatch(func() {
			m.syncCurrentFolderPageState()
		})
	}
}

func (m *MailModel) beginFolderSyncOp(acctID, folderID string) {
	normFolder := strings.TrimSpace(folderID)
	if normFolder == "" {
		normFolder = "INBOX"
	}
	key := acctID + "\x00" + normFolder
	m.syncScopeMu.Lock()
	m.syncFolderCounts[key]++
	snap := make(map[string]bool, len(m.syncFolderCounts))
	for k, c := range m.syncFolderCounts {
		if c > 0 {
			snap[k] = true
		}
	}
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingFolders.Set(snap)
	})
	m.beginSyncOp()
}

func (m *MailModel) endFolderSyncOp(acctID, folderID string, success bool) {
	normFolder := strings.TrimSpace(folderID)
	if normFolder == "" {
		normFolder = "INBOX"
	}
	key := acctID + "\x00" + normFolder
	m.syncScopeMu.Lock()
	if m.syncFolderCounts[key] <= 1 {
		delete(m.syncFolderCounts, key)
	} else {
		m.syncFolderCounts[key]--
	}
	snap := make(map[string]bool, len(m.syncFolderCounts))
	for k, c := range m.syncFolderCounts {
		if c > 0 {
			snap[k] = true
		}
	}
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingFolders.Set(snap)
	})
	m.endSyncOp(success)
}

func (m *MailModel) beginRoleSyncOp(role mail.FolderRole) {
	m.syncScopeMu.Lock()
	m.syncRoleCounts[role]++
	snap := make(map[mail.FolderRole]bool, len(m.syncRoleCounts))
	for k, c := range m.syncRoleCounts {
		if c > 0 {
			snap[k] = true
		}
	}
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingRoles.Set(snap)
	})
	m.beginSyncOp()
}

func (m *MailModel) endRoleSyncOp(role mail.FolderRole, success bool) {
	m.syncScopeMu.Lock()
	if m.syncRoleCounts[role] <= 1 {
		delete(m.syncRoleCounts, role)
	} else {
		m.syncRoleCounts[role]--
	}
	snap := make(map[mail.FolderRole]bool, len(m.syncRoleCounts))
	for k, c := range m.syncRoleCounts {
		if c > 0 {
			snap[k] = true
		}
	}
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingRoles.Set(snap)
	})
	m.endSyncOp(success)
}

func (m *MailModel) beginGlobalInboxSyncOp() {
	m.syncScopeMu.Lock()
	m.syncGlobalInbox++
	active := m.syncGlobalInbox > 0
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingGlobalInbox.Set(active)
	})
	m.beginSyncOp()
}

func (m *MailModel) endGlobalInboxSyncOp(success bool) {
	m.syncScopeMu.Lock()
	if m.syncGlobalInbox <= 1 {
		m.syncGlobalInbox = 0
	} else {
		m.syncGlobalInbox--
	}
	active := m.syncGlobalInbox > 0
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingGlobalInbox.Set(active)
	})
	m.endSyncOp(success)
}

func (m *MailModel) setSilentFolderSyncing(acctID, folderID string, active bool) {
	normFolder := strings.TrimSpace(folderID)
	if normFolder == "" {
		normFolder = "INBOX"
	}
	key := acctID + "\x00" + normFolder
	m.syncScopeMu.Lock()
	if active {
		m.syncFolderCounts[key]++
	} else if m.syncFolderCounts[key] <= 1 {
		delete(m.syncFolderCounts, key)
	} else {
		m.syncFolderCounts[key]--
	}
	snap := make(map[string]bool, len(m.syncFolderCounts))
	for k, c := range m.syncFolderCounts {
		if c > 0 {
			snap[k] = true
		}
	}
	m.syncScopeMu.Unlock()
	m.dispatch(func() {
		m.syncingFolders.Set(snap)
	})
}

func (m *MailModel) accountFolderIDByRole(acctID string, role mail.FolderRole) string {
	for _, f := range m.foldersByAcct.Peek()[acctID] {
		if f.Role == role && f.ID != "" {
			return f.ID
		}
	}
	if m.engine != nil {
		return m.engine.FolderIDByRole(acctID, role)
	}
	return ""
}

// SelectQuickView 点击顶部「快捷视图」：查看全部邮箱汇总，独立于下方具体邮箱文件夹，并按需并发流式同步对应远端目录。
func (m *MailModel) SelectQuickView(v QuickViewID) {
	m.ClearMultiSelection()
	m.clearUnreadSticky()
	m.clearFolderMenuOpen.Set(false)
	m.clearFolderConfirmMode.Set("")
	m.activeScope.Set(ScopeQuick)
	m.activeView.Set(v)
	m.activeAccountID.Set("")
	m.activeFolderID.Set("")
	m.activeFolderTxt.Set("")
	m.scrollListToTop()
	m.syncCurrentFolderPageState()
	m.ensureSelectionVisible()

	if role := quickViewFolderRole(v); role != "" && m.engine != nil && !m.isDemoMode.Peek() {
		go m.syncQuickViewRole(role, "")
	}
}

// SelectAccount 切换中栏顶部账号分段过滤器（保持当前快捷视图）。
func (m *MailModel) SelectAccount(acctID string) {
	m.ClearMultiSelection()
	m.clearUnreadSticky()
	m.clearFolderMenuOpen.Set(false)
	m.clearFolderConfirmMode.Set("")
	m.activeAccountID.Set(acctID)
	if acctID == "" && m.activeScope.Peek() == ScopeAccountFolder {
		m.activeScope.Set(ScopeQuick)
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	}
	m.syncCurrentFolderPageState()
	m.ensureSelectionVisible()

	if m.activeScope.Peek() == ScopeQuick && m.engine != nil && !m.isDemoMode.Peek() {
		if role := quickViewFolderRole(m.activeView.Peek()); role != "" {
			go m.syncQuickViewRole(role, acctID)
		}
		// 搜索状态下切换账号过滤标签时，自动为新选中的账号补发云端检索
		if strings.TrimSpace(m.searchQuery.Peek()) != "" {
			m.ScheduleRemoteSearch()
		}
	}
}

// syncQuickViewRole 并发流式拉取指定快捷角色视图（如已删除/归档/已发送/草稿箱/红旗）的各账号远端目录，
// 每个账号独立超时，谁先回来一批立刻上屏，避免个别慢账号卡死整个文件夹列表。
func (m *MailModel) syncQuickViewRole(role mail.FolderRole, onlyAccountID string) {
	if m.engine == nil || role == "" {
		return
	}
	var acctIDs []string
	if strings.TrimSpace(onlyAccountID) != "" {
		acctIDs = []string{strings.TrimSpace(onlyAccountID)}
	}
	// 所有目标账号的对应角色目录均在冷却期内时直接复用本地缓存，避免无意义闪烁“同步中…”
	if !m.engine.NeedsRoleSync(acctIDs, role, 3*time.Minute) {
		return
	}
	m.beginRoleSyncOp(role)
	limit := m.BackgroundSnapshot().SyncLimit
	if limit <= 0 {
		limit = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	defer cancel()
	n, err := m.engine.SyncRoleStream(ctx, acctIDs, role, limit, func() {
		m.reloadFromEngine()
	})
	if n > 0 {
		m.reloadFromEngine()
	}
	m.endRoleSyncOp(role, n > 0 || err == nil)
}

// SelectAccountFolder 点击左侧具体某个邮箱下的文件夹：与上方「快捷视图」彻底分开，不联动高亮上方。
func (m *MailModel) SelectAccountFolder(acctID, folderID, folderName string, _ mail.FolderRole) {
	m.ClearMultiSelection()
	m.clearUnreadSticky()
	m.clearFolderMenuOpen.Set(false)
	m.clearFolderConfirmMode.Set("")
	m.activeScope.Set(ScopeAccountFolder)
	m.activeAccountID.Set(acctID)
	m.activeFolderID.Set(folderID)
	m.activeFolderTxt.Set(folderName)
	m.scrollListToTop()
	m.syncCurrentFolderPageState()
	m.ensureSelectionVisible()

	// 若该远端文件夹尚未在冷却期内同步过（跨重启持久化生效），通过优先通道立即执行轻量 UID 增量同步；
	// 若该子目录本地仍存在未读邮件，缩短冷却至 30 秒，确保跨设备已读状态切入即同步。
	cooldown := 5 * time.Minute
	if strings.EqualFold(strings.TrimSpace(folderID), "INBOX") {
		cooldown = 2 * time.Minute
	} else if m.sidebarBadges.Peek().folderUnread[acctFolderKey{acctID: acctID, folderID: folderID}] > 0 {
		cooldown = 30 * time.Second
	}
	if m.engine != nil && !m.isDemoMode.Peek() && folderID != "" && !m.engine.RecentlySyncedFolder(acctID, folderID, cooldown) {
		go m.syncSpecificFolder(acctID, folderID)
	}
}

func (m *MailModel) syncCurrentFolderPageState() {
	if m.engine == nil || m.isDemoMode.Peek() {
		m.folderHasMore.Set(false)
		m.folderLoadingMore.Set(false)
		m.folderLoadedCount.Set(0)
		m.folderTotalCount.Set(0)
		return
	}
	if m.activeScope.Peek() == ScopeAccountFolder {
		acctID, folderID := m.activeAccountID.Peek(), m.activeFolderID.Peek()
		ps := m.engine.FolderPage(acctID, folderID)
		m.folderHasMore.Set(ps.HasMore)
		m.folderLoadingMore.Set(ps.LoadingMore)
		m.folderLoadedCount.Set(ps.LoadedMessages)
		m.folderTotalCount.Set(int(ps.TotalMessages))
		return
	}
	if m.activeScope.Peek() == ScopeQuick && m.activeView.Peek() == ViewAllInbox {
		if acctID := m.activeAccountID.Peek(); acctID != "" {
			ps := m.engine.FolderPage(acctID, "INBOX")
			m.folderHasMore.Set(ps.HasMore)
			m.folderLoadingMore.Set(ps.LoadingMore)
			m.folderLoadedCount.Set(ps.LoadedMessages)
			m.folderTotalCount.Set(int(ps.TotalMessages))
			return
		}
	}
	m.folderHasMore.Set(false)
	m.folderLoadingMore.Set(false)
	m.folderLoadedCount.Set(0)
	m.folderTotalCount.Set(0)
}

func (m *MailModel) syncSpecificFolder(acctID, folderID string) {
	m.beginFolderSyncOp(acctID, folderID)
	limit := m.BackgroundSnapshot().SyncLimit
	if limit <= 0 {
		limit = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	go func() {
		select {
		case <-m.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	_, err := m.engine.SyncAccount(ctx, acctID, mail.SyncOptions{
		FolderID:   folderID,
		MaxResults: limit,
		Priority:   true,
		OnBatch: func(_ []mail.Message) {
			m.reloadFromEngine()
		},
	})
	m.reloadFromEngine()
	m.endFolderSyncOp(acctID, folderID, err == nil || errors.Is(err, context.Canceled))
}

// LoadMoreCurrentFolder 滚动接近分类文件夹（或单账号收件箱）底部时自动按页拉取更早的历史邮件。
func (m *MailModel) LoadMoreCurrentFolder() {
	if m.engine == nil || m.isDemoMode.Peek() || m.folderLoadingMore.Peek() || m.activeFolderFullSyncing.Peek() {
		return
	}
	acctID := m.activeAccountID.Peek()
	folderID := m.activeFolderID.Peek()
	if m.activeScope.Peek() == ScopeQuick && m.activeView.Peek() == ViewAllInbox && acctID != "" {
		folderID = "INBOX"
	} else if m.activeScope.Peek() != ScopeAccountFolder {
		return
	}
	if acctID == "" || folderID == "" {
		return
	}
	ps := m.engine.FolderPage(acctID, folderID)
	if ps.LoadingMore {
		return
	}
	limit := m.syncLimit.Peek()
	if limit <= 0 {
		limit = 50
	}
	// 当重启后尚未建立分页游标（OldestSeq==0）时，主动同步一次远端目录以刷新真实总数与历史邮件
	if ps.OldestSeq == 0 {
		m.folderLoadingMore.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_, err := m.engine.SyncAccount(ctx, acctID, mail.SyncOptions{
				FolderID:   folderID,
				MaxResults: limit,
				Priority:   true,
				OnBatch: func(_ []mail.Message) {
					m.reloadFromEngine()
				},
			})
			m.reloadFromEngine()
			m.dispatch(func() {
				m.folderLoadingMore.Set(false)
				m.syncCurrentFolderPageState()
				if err != nil {
					m.Notify("加载更早邮件失败：" + err.Error())
				} else if !m.folderHasMore.Peek() {
					m.Notify("已加载全部历史邮件")
				}
			})
		}()
		return
	}
	if !ps.HasMore || ps.OldestSeq <= 1 {
		m.folderHasMore.Set(false)
		return
	}
	m.folderLoadingMore.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_, hasMore, err := m.engine.LoadOlderMessages(ctx, acctID, folderID, limit, func() {
			m.reloadFromEngine()
		})
		m.reloadFromEngine()
		m.dispatch(func() {
			m.folderLoadingMore.Set(false)
			m.folderHasMore.Set(hasMore)
			m.syncCurrentFolderPageState()
			if err != nil {
				m.Notify("加载更早邮件失败：" + err.Error())
			}
		})
	}()
}

func formatFullSyncScopeKey(scope NavScope, view QuickViewID, acctID, folderID string) string {
	if scope == ScopeAccountFolder {
		f := strings.TrimSpace(folderID)
		if f == "" {
			f = "INBOX"
		}
		return "folder:" + strings.TrimSpace(acctID) + "\x00" + f
	}
	return "quick:" + string(view) + "\x00" + strings.TrimSpace(acctID)
}

func (m *MailModel) currentFullSyncScopeKeyReactive() string {
	return formatFullSyncScopeKey(
		m.activeScope.Get(),
		m.activeView.Get(),
		m.activeAccountID.Get(),
		m.activeFolderID.Get(),
	)
}

func (m *MailModel) currentFullSyncScopeKeyPeek() string {
	return formatFullSyncScopeKey(
		m.activeScope.Peek(),
		m.activeView.Peek(),
		m.activeAccountID.Peek(),
		m.activeFolderID.Peek(),
	)
}

func (m *MailModel) accountDisplayLabelPeek(acctID string) string {
	for _, a := range m.accounts.Peek() {
		if a.ID == acctID {
			if a.Label != "" {
				return a.Label
			}
			if a.DisplayName != "" {
				return a.DisplayName
			}
			return a.Email
		}
	}
	return ""
}

// resolveCurrentFolderSyncTargets 解析当前列表视图对应的全部待同步远端文件夹与友好标题。
func (m *MailModel) resolveCurrentFolderSyncTargets() ([]mail.FolderSyncTarget, string) {
	scope := m.activeScope.Peek()
	acctID := strings.TrimSpace(m.activeAccountID.Peek())

	if scope == ScopeAccountFolder {
		folderID := strings.TrimSpace(m.activeFolderID.Peek())
		if folderID == "" {
			folderID = "INBOX"
		}
		if acctID == "" {
			return nil, ""
		}
		title := strings.TrimSpace(m.activeFolderTxt.Peek())
		if title == "" {
			title = folderID
		}
		if len(m.accounts.Peek()) > 1 {
			if lbl := m.accountDisplayLabelPeek(acctID); lbl != "" {
				title = lbl + " · " + title
			}
		}
		return []mail.FolderSyncTarget{{AccountID: acctID, FolderID: folderID}}, title
	}

	view := m.activeView.Peek()
	var title string
	switch view {
	case ViewAllUnread:
		title = "所有未读"
	case ViewFlagged:
		title = "红旗邮件"
	case ViewDrafts:
		title = "草稿箱"
	case ViewSent:
		title = "已发送"
	case ViewArchive:
		title = "归档"
	case ViewTrash:
		title = "已删除"
	default:
		title = "所有收件箱"
	}
	if acctID != "" {
		if lbl := m.accountDisplayLabelPeek(acctID); lbl != "" {
			title = lbl + " · " + title
		}
	}

	allAccts := m.accounts.Peek()
	var targetAccts []mail.AccountConfig
	if acctID != "" {
		for _, a := range allAccts {
			if a.ID == acctID {
				targetAccts = append(targetAccts, a)
				break
			}
		}
	} else {
		targetAccts = allAccts
	}

	role := quickViewFolderRole(view)
	targets := make([]mail.FolderSyncTarget, 0, len(targetAccts))
	for _, a := range targetAccts {
		var folderID string
		switch {
		case role == "":
			folderID = m.accountFolderIDByRole(a.ID, mail.RoleInbox)
			if folderID == "" {
				folderID = "INBOX"
			}
		case role == mail.RoleStarred:
			// 部分标准 IMAP 邮局没有独立红旗目录，回退同步其收件箱以确保红旗邮件完整拉取
			folderID = m.accountFolderIDByRole(a.ID, mail.RoleStarred)
			if folderID == "" {
				folderID = m.accountFolderIDByRole(a.ID, mail.RoleInbox)
			}
			if folderID == "" {
				folderID = "INBOX"
			}
		default:
			folderID = m.accountFolderIDByRole(a.ID, role)
		}
		if folderID != "" {
			targets = append(targets, mail.FolderSyncTarget{
				AccountID: a.ID,
				FolderID:  folderID,
			})
		}
	}
	return targets, title
}

// CancelFullFolderSync 停止当前正在执行的文件夹全量同步（已同步落库的邮件完整保留）。
func (m *MailModel) CancelFullFolderSync() {
	m.fullSyncMu.Lock()
	cancel := m.fullSyncCancel
	m.fullSyncCancel = nil
	m.fullSyncMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// SyncAllCurrentFolder 将当前列表所在文件夹的全部远端邮件增量同步到本地；若当前文件夹正在全量同步中，则点击停止。
func (m *MailModel) SyncAllCurrentFolder() {
	if m.engine == nil || m.isDemoMode.Peek() {
		m.Notify("当前处于演示模式")
		return
	}
	if len(m.accounts.Peek()) == 0 {
		m.Notify("尚未添加邮箱账号，点击「+ 添加邮箱」接入真实邮箱")
		return
	}

	scopeKey := m.currentFullSyncScopeKeyPeek()
	if m.fullSyncActive.Peek() && m.fullSyncScopeKey.Peek() == scopeKey {
		m.CancelFullFolderSync()
		return
	}

	targets, title := m.resolveCurrentFolderSyncTargets()
	if len(targets) == 0 {
		m.Notify("当前视图没有可同步的远端文件夹")
		return
	}

	// 若此前有其他目录在后台全量同步，先取消旧任务（已入库数据完整保留），由当前目录接管
	ctx, cancel := context.WithCancel(context.Background())
	m.fullSyncMu.Lock()
	prevCancel := m.fullSyncCancel
	m.fullSyncSeq++
	seq := m.fullSyncSeq
	m.fullSyncCancel = cancel
	m.fullSyncMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	go func() {
		select {
		case <-m.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	m.fullSyncActive.Set(true)
	m.fullSyncScopeKey.Set(scopeKey)
	m.fullSyncSynced.Set(0)
	m.fullSyncTotal.Set(0)
	for _, tgt := range targets {
		m.beginFolderSyncOp(tgt.AccountID, tgt.FolderID)
	}

	go func() {
		defer cancel()
		var (
			lastSynced = -1
			lastTotal  = -1
			lastReload time.Time
			progMu     sync.Mutex
		)
		prog, doneCount, syncErr := m.engine.SyncTargetsAll(ctx, targets, func(p mail.FolderAllSyncProgress) {
			progMu.Lock()
			changed := p.Synced != lastSynced || p.Total != lastTotal
			if changed {
				lastSynced = p.Synced
				lastTotal = p.Total
			}
			progMu.Unlock()
			if !changed {
				return
			}
			m.dispatch(func() {
				m.fullSyncMu.Lock()
				current := m.fullSyncSeq == seq
				m.fullSyncMu.Unlock()
				if !current {
					return
				}
				m.fullSyncSynced.Set(p.Synced)
				m.fullSyncTotal.Set(p.Total)
			})
		}, func() {
			// 多账号共用刷新窗口，在创建全量快照前合并通知，退出时强制再刷新一次。
			progMu.Lock()
			if time.Since(lastReload) < 200*time.Millisecond {
				progMu.Unlock()
				return
			}
			lastReload = time.Now()
			progMu.Unlock()
			m.reloadFromEngine()
		})

		// 在协程退出触发 defer cancel() 前锁定取消状态，避免 m.dispatch 异步回调执行时读到已被 defer cancel() 取消的 ctx.Err()
		canceled := errors.Is(syncErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)

		m.reloadFromEngine()
		// 大批量全量同步结束后温和收缩 SQLite 页缓存与 Go 空闲内存页，避免堆峰长期滞留
		if m.engine != nil {
			m.engine.ReclaimMemory(false)
		}
		ok := syncErr == nil || canceled
		for _, tgt := range targets {
			m.endFolderSyncOp(tgt.AccountID, tgt.FolderID, ok)
		}

		m.dispatch(func() {
			m.fullSyncMu.Lock()
			isLatest := m.fullSyncSeq == seq
			if isLatest {
				m.fullSyncCancel = nil
			}
			m.fullSyncMu.Unlock()
			if !isLatest {
				return
			}
			m.fullSyncActive.Set(false)
			m.fullSyncScopeKey.Set("")
			m.fullSyncSynced.Set(0)
			m.fullSyncTotal.Set(0)
			m.syncCurrentFolderPageState()

			switch {
			case canceled:
				if prog.Synced > 0 {
					m.Notify(fmt.Sprintf("已停止同步「%s」，已保留 %d 封邮件", title, prog.Synced))
				} else {
					m.Notify(fmt.Sprintf("已停止同步「%s」", title))
				}
			case doneCount == 0 && syncErr != nil:
				m.Notify(fmt.Sprintf("同步「%s」失败：%s", title, syncErr.Error()))
			case syncErr != nil && doneCount > 0:
				m.Notify(fmt.Sprintf("「%s」已同步 %d 封，部分账号同步失败", title, prog.Synced))
			default:
				m.flashListToolbarConfirm("sync-all")
				total := max(prog.Synced, prog.Total)
				if total == 0 {
					m.Notify(fmt.Sprintf("「%s」暂无邮件", title))
				} else {
					m.Notify(fmt.Sprintf("已同步「%s」全部 %d 封邮件", title, total))
				}
			}
		})
	}()
}

// ClearCurrentFolderAll 清空当前非收件箱文件夹的全部邮件：
// permanent=false 全部移至废纸篓，permanent=true 云端彻底删除；严禁对收件箱执行。
func (m *MailModel) ClearCurrentFolderAll(permanent bool) {
	if !m.canClearCurrentFolder.Peek() {
		m.Notify("不支持一键清空收件箱")
		return
	}
	if m.clearFolderBusy.Peek() {
		return
	}
	m.clearFolderMenuOpen.Set(false)
	m.clearFolderConfirmMode.Set("")

	inTrash := m.currentFolderIsTrash.Peek()
	effectivePerm := permanent || inTrash

	// 演示模式直接更新内存列表
	if m.engine == nil || m.isDemoMode.Peek() {
		list := m.filteredMessages.Peek()
		if len(list) == 0 {
			m.Notify("当前文件夹暂无邮件")
			return
		}
		idSet := make(map[string]bool, len(list))
		for _, item := range list {
			idSet[item.ID] = true
		}
		snap := m.captureSelectionSnapshot()
		cur := m.messages.Peek()
		next := make([]mail.Message, 0, len(cur))
		var delta folderCountDeltaTracker
		for _, msg := range cur {
			if idSet[msg.ID] {
				before := msg
				if !effectivePerm {
					msg.Deleted = true
					msg.Archived = false
					msg.FolderRole = mail.RoleTrash
					if trashID := m.accountFolderIDByRole(msg.AccountID, mail.RoleTrash); trashID != "" {
						msg.FolderIDs = []string{trashID}
					} else {
						msg.FolderIDs = nil
					}
					after := msg
					delta.recordTransition(&before, &after)
					next = append(next, after)
				} else {
					delta.recordTransition(&before, nil)
				}
				continue
			}
			next = append(next, msg)
		}
		m.messages.Set(next)
		m.applyFolderCountDeltas(&delta)
		m.ClearMultiSelection()
		m.selectNextAfterRemoval(snap, idSet)
		m.flashListToolbarConfirm("clear-folder")
		if effectivePerm {
			m.Notify(fmt.Sprintf("已彻底清空 %d 封邮件", len(list)))
		} else {
			m.Notify(fmt.Sprintf("已将全部 %d 封邮件移至废纸篓", len(list)))
		}
		return
	}

	if len(m.accounts.Peek()) == 0 {
		m.Notify("尚未添加邮箱账号")
		return
	}
	targets, title := m.resolveCurrentFolderSyncTargets()
	// 二次安全护栏：过滤掉任何误入的收件箱目标
	safeTargets := make([]mail.FolderSyncTarget, 0, len(targets))
	for _, t := range targets {
		if strings.EqualFold(strings.TrimSpace(t.FolderID), "INBOX") {
			continue
		}
		safeTargets = append(safeTargets, t)
	}
	if len(safeTargets) == 0 {
		m.Notify("当前文件夹没有可清空的远端目录")
		return
	}

	m.clearFolderBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		go func() {
			select {
			case <-m.stopCh:
				cancel()
			case <-ctx.Done():
			}
		}()

		cleared, failed, touchedAccts, firstErr := m.engine.ClearTargetsAllMessages(ctx, safeTargets, effectivePerm)
		if !effectivePerm {
			for _, acctID := range touchedAccts {
				m.syncAccountTrashFolderSilent(acctID)
			}
		}
		m.reloadFromEngine()
		m.dispatch(func() {
			m.clearFolderBusy.Set(false)
			m.ClearMultiSelection()
			m.syncCurrentFolderPageState()
			m.ensureSelectionVisible()
			m.RefreshLocalStorageStats()
			if failed > 0 && len(touchedAccts) == 0 && firstErr != nil {
				m.Notify(fmt.Sprintf("清空「%s」失败：%s", title, firstErr.Error()))
				return
			}
			m.flashListToolbarConfirm("clear-folder")
			if cleared == 0 {
				m.Notify(fmt.Sprintf("「%s」暂无邮件", title))
				return
			}
			if effectivePerm {
				m.Notify(fmt.Sprintf("已彻底清空「%s」全部 %d 封邮件", title, cleared))
			} else {
				m.Notify(fmt.Sprintf("已将「%s」全部 %d 封邮件移至废纸篓", title, cleared))
			}
		})
	}()
}

func (m *MailModel) ToggleAccountExpanded(acctID string) {
	old := m.expandedAcct.Peek()
	next := make(map[string]bool, len(old)+1)
	for k, v := range old {
		next[k] = v
	}
	next[acctID] = !next[acctID]
	m.expandedAcct.Set(next)
}

func (m *MailModel) ensureSelectionVisible() {
	list := m.filteredMessages.Peek()
	if len(list) == 0 {
		m.selectedID.Set("")
		m.activeReaderID.Set("")
		return
	}
	cur := m.selectedID.Peek()
	for _, e := range list {
		if e.ID == cur {
			return
		}
	}
	m.readerScroll.ScrollTo(0, 0)
	m.htmlBodyHeight.Set(220)
	m.selectedID.Set(list[0].ID)
	m.activeReaderID.Set(list[0].ID)
}

// selectionSnapshot 记录删除/移除前的列表分组顺序与当前焦点位置，
// 便于移除后优先顺延选中紧邻的下一封（位于末尾时退选上一封），支持连续快速删除。
type selectionSnapshot struct {
	groups         []MessageGroup
	selectedLeadID string
	activeReaderID string
	anchorGroupIdx int
	anchorMsgIdx   int
}

func (m *MailModel) captureSelectionSnapshot() selectionSnapshot {
	groups := m.filteredGroups.Peek()
	selLead := m.selectedID.Peek()
	activeID := m.activeReaderID.Peek()
	if activeID == "" || activeID == readerCollapsedSentinel {
		activeID = selLead
	}
	snap := selectionSnapshot{
		groups:         groups,
		selectedLeadID: selLead,
		activeReaderID: activeID,
		anchorGroupIdx: -1,
		anchorMsgIdx:   -1,
	}
	for gi, g := range groups {
		if g.LeadID == selLead {
			snap.anchorGroupIdx = gi
			break
		}
	}
	if snap.anchorGroupIdx < 0 && (selLead != "" || activeID != "") {
		for gi, g := range groups {
			for mi, msg := range g.Messages {
				if msg.ID == activeID || msg.ID == selLead {
					snap.anchorGroupIdx = gi
					snap.anchorMsgIdx = mi
					break
				}
			}
			if snap.anchorGroupIdx >= 0 {
				break
			}
		}
	}
	if snap.anchorGroupIdx >= 0 && snap.anchorMsgIdx < 0 {
		for mi, msg := range groups[snap.anchorGroupIdx].Messages {
			if msg.ID == activeID || msg.ID == selLead {
				snap.anchorMsgIdx = mi
				break
			}
		}
		if snap.anchorMsgIdx < 0 {
			snap.anchorMsgIdx = 0
		}
	}
	return snap
}

func (m *MailModel) focusAfterRemoval(leadID, readerID string) {
	m.readerScroll.ScrollTo(0, 0)
	m.htmlBodyHeight.Set(540)
	m.aiSummaryErr.Set("")
	m.selectionAnchorID = leadID
	m.selectedID.Set(leadID)
	m.activeReaderID.Set(readerID)
	m.ensureFullBodyForID(readerID)
}

func (m *MailModel) selectNextAfterRemoval(snap selectionSnapshot, removedIDs map[string]bool) {
	newGroups := m.filteredGroups.Peek()
	if len(newGroups) == 0 {
		m.selectedID.Set("")
		m.activeReaderID.Set("")
		m.selectionAnchorID = ""
		return
	}

	// 建立新列表中“任意成员 ID -> 所属新分组 LeadID”的索引，兼容聚合组领头变更场景。
	memberToNewLead := make(map[string]string, len(newGroups)*2)
	for _, ng := range newGroups {
		memberToNewLead[ng.LeadID] = ng.LeadID
		for _, msg := range ng.Messages {
			memberToNewLead[msg.ID] = ng.LeadID
		}
	}

	// 1. 若删除的是其他非当前选中邮件（例如右键删除未选中行），保持当前阅读焦点不变。
	curFocus := snap.activeReaderID
	if curFocus == "" {
		curFocus = snap.selectedLeadID
	}
	if curFocus != "" && !removedIDs[curFocus] {
		if newLead, ok := memberToNewLead[curFocus]; ok {
			if m.selectedID.Peek() != newLead {
				m.selectedID.Set(newLead)
				m.selectionAnchorID = newLead
			}
			if m.activeReaderID.Peek() != curFocus {
				m.activeReaderID.Set(curFocus)
			}
			return
		}
	}

	// 2. 若在聚合组内删除了当前展开的单封，但同组仍有剩余邮件，优先顺延至同组下一封（末尾退选上一封）。
	if snap.anchorGroupIdx >= 0 && snap.anchorGroupIdx < len(snap.groups) {
		prevMsgs := snap.groups[snap.anchorGroupIdx].Messages
		if len(prevMsgs) > 1 {
			msgStart := snap.anchorMsgIdx
			if msgStart < 0 {
				msgStart = 0
			}
			for i := msgStart + 1; i < len(prevMsgs); i++ {
				id := prevMsgs[i].ID
				if newLead, ok := memberToNewLead[id]; ok {
					m.focusAfterRemoval(newLead, id)
					return
				}
			}
			for i := msgStart - 1; i >= 0; i-- {
				id := prevMsgs[i].ID
				if newLead, ok := memberToNewLead[id]; ok {
					m.focusAfterRemoval(newLead, id)
					return
				}
			}
		}
	}

	// 3. 当前行（或整组）已移出列表：按删除前顺序优先选中紧邻的下一行；若已在末尾则退选上一行。
	findSurvivingLead := func(g MessageGroup) (string, bool) {
		if newLead, ok := memberToNewLead[g.LeadID]; ok {
			return newLead, true
		}
		for _, msg := range g.Messages {
			if newLead, ok := memberToNewLead[msg.ID]; ok {
				return newLead, true
			}
		}
		return "", false
	}

	startIdx := snap.anchorGroupIdx
	if startIdx < 0 && len(removedIDs) > 0 {
		for gi, g := range snap.groups {
			if removedIDs[g.LeadID] {
				startIdx = gi
				break
			}
			for _, msg := range g.Messages {
				if removedIDs[msg.ID] {
					startIdx = gi
					break
				}
			}
			if startIdx >= 0 {
				break
			}
		}
	}
	if startIdx >= 0 && startIdx < len(snap.groups) {
		for i := startIdx + 1; i < len(snap.groups); i++ {
			if newLead, ok := findSurvivingLead(snap.groups[i]); ok {
				m.focusAfterRemoval(newLead, newLead)
				return
			}
		}
		for i := startIdx - 1; i >= 0; i-- {
			if newLead, ok := findSurvivingLead(snap.groups[i]); ok {
				m.focusAfterRemoval(newLead, newLead)
				return
			}
		}
	}

	m.focusAfterRemoval(newGroups[0].LeadID, newGroups[0].LeadID)
}

func (m *MailModel) mutateMessage(id string, fn func(e *mail.Message)) bool {
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	changed := false
	var delta folderCountDeltaTracker
	for i := range next {
		if next[i].ID == id {
			before := next[i]
			fn(&next[i])
			after := next[i]
			delta.recordTransition(&before, &after)
			changed = true
			break
		}
	}
	if changed {
		m.messages.Set(next)
		m.applyFolderCountDeltas(&delta)
	}
	return changed
}

func (m *MailModel) ToggleStar(id string) {
	var target *mail.Message
	var nowStarred bool
	if !m.mutateMessage(id, func(e *mail.Message) {
		e.Starred = !e.Starred
		nowStarred = e.Starred
		cp := *e
		target = &cp
	}) {
		return
	}
	if nowStarred {
		m.Notify("已标星并加入红旗邮件")
	} else {
		m.Notify("已取消标星")
	}
	if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := m.engine.SetStarred(ctx, target.AccountID, target.RemoteID, nowStarred); err != nil {
				log.Printf("[mail] 远端标星同步失败: %v", err)
			}
		}()
	}
}

func (m *MailModel) MarkUnread(id string) {
	var target *mail.Message
	if !m.mutateMessage(id, func(e *mail.Message) {
		e.Unread = true
		cp := *e
		target = &cp
	}) {
		return
	}
	m.Notify("已标记为未读")
	if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
		m.engine.SetReadLocal(target.AccountID, target.RemoteID, false)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			if err := m.engine.SetRead(ctx, target.AccountID, target.RemoteID, false); err != nil {
				log.Printf("[mail] 远端标记未读失败: %v", err)
			}
		}()
	}
}

// MarkRead 将指定邮件及其跨目录同 MessageID 副本标记为已读并异步同步至远端服务器。
func (m *MailModel) MarkRead(id string) {
	readTargets := m.markSingleMessageAndCopiesRead(id)
	if len(readTargets) == 0 {
		return
	}
	m.syncReadTargetsRemote(readTargets)
}

// OpenMessageByID 按邮件 ID 定位并打开对应邮件阅读视图；
// 若目标邮件已不在本地列表中（如已被发件人撤回或删除），自动收起遮挡弹窗、复位筛选并提示用户。
func (m *MailModel) OpenMessageByID(id string) {
	id = strings.TrimSpace(id)
	if id == "" || strings.HasPrefix(id, "test-notify-") {
		return
	}
	msgs := m.messages.Peek()
	if idx, ok := m.messageIdxByID.Peek()[id]; ok && idx >= 0 && idx < len(msgs) {
		m.JumpToContactMessage(msgs[idx])
		return
	}
	for _, msg := range msgs {
		if msg.ID == id {
			m.JumpToContactMessage(msg)
			return
		}
	}
	m.resetOverlaysAndFiltersForJump()
	m.SelectQuickView(ViewAllUnread)
	m.Notify("未找到该邮件，可能已被撤回或删除")
}

func (m *MailModel) ArchiveMessage(id string) {
	var (
		target        *mail.Message
		prevFolderIDs []string
		prevRole      mail.FolderRole
	)
	if !m.mutateMessage(id, func(e *mail.Message) {
		prevFolderIDs = append([]string(nil), e.FolderIDs...)
		prevRole = e.FolderRole
		e.Archived = true
		cp := *e
		target = &cp
	}) {
		return
	}
	m.ensureSelectionVisible()

	// 串行化归档与撤销归档，并将云端返回的新 RemoteID 交给撤销协程，避免并发乱序与旧 INBOX UID 导致撤销失效
	var (
		archiveDone   = make(chan struct{})
		archivedRID   string
		archiveFailed bool
	)
	if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
		origAcctID := target.AccountID
		origRID := target.RemoteID
		go func() {
			defer close(archiveDone)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			newRID, err := m.engine.ArchiveWithResult(ctx, origAcctID, origRID)
			if err != nil {
				archiveFailed = true
				log.Printf("[mail] 归档邮件失败 (%s): %s", target.ID, applog.Sanitize(err.Error()))
				m.reloadFromEngine()
				m.dispatch(func() {
					m.Notify("归档失败：" + err.Error())
				})
				return
			}
			archivedRID = newRID
		}()
	} else {
		close(archiveDone)
	}
	m.NotifyWithAction("邮件已归档", "撤销", func() {
		m.mutateMessage(id, func(e *mail.Message) {
			e.Archived = false
			e.FolderRole = prevRole
			e.FolderIDs = prevFolderIDs
		})
		m.selectedID.Set(id)
		if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
			acctID := target.AccountID
			fallbackRID := target.RemoteID
			msgID := target.MessageID
			go func() {
				<-archiveDone
				if archiveFailed {
					return
				}
				rid := archivedRID
				if rid == "" {
					rid = fallbackRID
				}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				_ = m.engine.UnarchiveWithHint(ctx, acctID, rid, msgID)
				m.reloadFromEngine()
			}()
		}
	})
}

func (m *MailModel) DeleteMessage(id string) {
	snap := m.captureSelectionSnapshot()
	var (
		target        *mail.Message
		prevFolderIDs []string
		prevRole      mail.FolderRole
		prevArchived  bool
		wasInTrash    bool
	)
	for _, item := range m.messages.Peek() {
		if item.ID == id {
			wasInTrash = item.Deleted || item.FolderRole == mail.RoleTrash
			break
		}
	}
	if wasInTrash {
		// 废纸篓内再次删除为不可逆永久清除，走彻底删除语义，不误弹无效的「撤销」提示
		if !m.mutateMessage(id, func(e *mail.Message) {
			cp := *e
			target = &cp
		}) {
			return
		}
		cur := m.messages.Peek()
		next := make([]mail.Message, 0, len(cur))
		for _, item := range cur {
			if item.ID != id {
				next = append(next, item)
			}
		}
		m.messages.Set(next)
		m.selectNextAfterRemoval(snap, map[string]bool{id: true})
		if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
			acctID, remoteID := target.AccountID, target.RemoteID
			pendingTarget := []mail.Message{*target}
			delSeq := m.engine.BeginPendingPermanentDelete(pendingTarget)
			go func() {
				defer m.engine.EndPendingDeletes(pendingTarget, delSeq)
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				_, err := m.engine.TrashWithResult(ctx, acctID, remoteID)
				cancel()
				if err != nil {
					m.engine.EndPendingDeletes(pendingTarget, delSeq)
					log.Printf("[mail] 彻底删除废纸篓邮件失败 (%s): %s", target.ID, applog.Sanitize(err.Error()))
					m.reloadFromEngine()
					m.dispatch(func() {
						m.Notify("彻底删除失败：" + err.Error())
					})
					return
				}
				m.reloadFromEngine()
			}()
		}
		m.Notify("已彻底删除邮件")
		return
	}

	if !m.mutateMessage(id, func(e *mail.Message) {
		prevFolderIDs = append([]string(nil), e.FolderIDs...)
		prevRole = e.FolderRole
		prevArchived = e.Archived
		e.Deleted = true
		e.Archived = false
		e.FolderRole = mail.RoleTrash
		if trashID := m.accountFolderIDByRole(e.AccountID, mail.RoleTrash); trashID != "" {
			e.FolderIDs = []string{trashID}
		} else {
			e.FolderIDs = nil
		}
		cp := *e
		target = &cp
	}) {
		return
	}
	m.selectNextAfterRemoval(snap, map[string]bool{id: true})

	origFolderID := "INBOX"
	if len(prevFolderIDs) > 0 && strings.TrimSpace(prevFolderIDs[0]) != "" {
		origFolderID = prevFolderIDs[0]
	}
	var (
		trashDone   = make(chan struct{})
		trashedRID  string
		trashFailed bool
		undoFlag    atomic.Bool
	)
	if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
		acctID, remoteID := target.AccountID, target.RemoteID
		pendingTarget := []mail.Message{*target}
		delSeq := m.engine.BeginPendingTrash(pendingTarget)
		go func() {
			defer close(trashDone)
			defer m.engine.EndPendingDeletes(pendingTarget, delSeq)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			newRID, err := m.engine.TrashWithResult(ctx, acctID, remoteID)
			cancel()
			if err != nil {
				trashFailed = true
				m.engine.EndPendingDeletes(pendingTarget, delSeq)
				log.Printf("[mail] 移至废纸篓失败 (%s): %s", target.ID, applog.Sanitize(err.Error()))
				m.reloadFromEngine()
				m.dispatch(func() {
					m.Notify("移至废纸篓失败：" + err.Error())
				})
				return
			}
			trashedRID = newRID
			if !undoFlag.Load() {
				m.syncAccountTrashFolderSilent(acctID)
			}
		}()
	} else {
		close(trashDone)
	}
	m.NotifyWithAction("已移至已删除", "撤销", func() {
		undoFlag.Store(true)
		m.mutateMessage(id, func(e *mail.Message) {
			e.Deleted = false
			e.Archived = prevArchived
			e.FolderRole = prevRole
			e.FolderIDs = prevFolderIDs
		})
		m.selectionAnchorID = id
		m.selectedID.Set(id)
		m.activeReaderID.Set(id)
		if target != nil && m.engine != nil && target.Provider != mail.ProviderDemo {
			acctID := target.AccountID
			origRID := target.RemoteID
			msgID := target.MessageID
			destBox := origFolderID
			m.engine.ClearPendingDelete(acctID, origRID)
			go func() {
				// 等待云端 Trash 完成拿到最新 RemoteID 后再执行 Untrash，彻底消除竞态与旧 UID 空转
				<-trashDone
				if trashFailed {
					return
				}
				rid := trashedRID
				if rid == "" {
					rid = origRID
				}
				m.engine.ClearPendingDelete(acctID, origRID)
				m.engine.ClearPendingDelete(acctID, rid)
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_ = m.engine.UntrashToWithHint(ctx, acctID, rid, msgID, destBox)
				m.reloadFromEngine()
			}()
		}
	})
}

func (m *MailModel) syncAccountTrashFolderSilent(acctID string) {
	if m.engine == nil || acctID == "" {
		return
	}
	// 后台协程禁止访问 UI Signal m.foldersByAcct，统一从带锁的引擎读取废纸篓目录 ID
	trashID := m.engine.FolderIDByRole(acctID, mail.RoleTrash)
	if trashID == "" {
		m.reloadFromEngine()
		return
	}
	m.syncFolderAfterMoveSilent(acctID, trashID)
}

// syncFolderAfterMoveSilent 在云端 MOVE/COPY 完成后延迟对齐目标目录新 UID：
// 兼顾部分 IMAP 服务器的异步索引延迟，首次等 450ms，若新邮件尚未入索引则 1.2s 后自动补查一次。
func (m *MailModel) syncFolderAfterMoveSilent(acctID, folderID string) {
	if m.engine == nil || acctID == "" || folderID == "" {
		return
	}
	wait := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-m.stopCh:
			return false
		case <-timer.C:
			return true
		}
	}
	if !wait(450 * time.Millisecond) {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = m.engine.SyncAccount(ctx, acctID, mail.SyncOptions{
			FolderID:   folderID,
			MaxResults: 30,
			Priority:   true,
		})
		cancel()
		m.reloadFromEngine()
		if !m.engine.HasPendingMoveInFolder(acctID, folderID) {
			return
		}
		if attempt == 0 && !wait(1200*time.Millisecond) {
			return
		}
	}
}

// IsSenderAggregated 响应式判断指定发件人是否已开启按发件人聚合。
func (m *MailModel) IsSenderAggregated(fromName, fromEmail string) bool {
	return isSenderAggregated(m.aggregatedSenders.Get(), mail.Message{
		FromName:  fromName,
		FromEmail: fromEmail,
	})
}

// IsSenderAggregatedPeek 非订阅方式判断指定发件人是否已开启按发件人聚合。
func (m *MailModel) IsSenderAggregatedPeek(fromName, fromEmail string) bool {
	return isSenderAggregated(m.aggregatedSenders.Peek(), mail.Message{
		FromName:  fromName,
		FromEmail: fromEmail,
	})
}

func (m *MailModel) AggregateSender(sender string) {
	m.AggregateSenderByMsg(mail.Message{FromName: sender})
}

// AggregateSenderByMsg 为指定邮件的发件人开启按发件人聚合，并将选中态对齐到新聚合组。
func (m *MailModel) AggregateSenderByMsg(msg mail.Message) {
	key := senderAggregateKey(msg.FromName, msg.FromEmail)
	if key == "" {
		return
	}
	displayName, _ := m.ResolveContactDisplayPeek(msg.FromName, msg.FromEmail)
	if strings.TrimSpace(displayName) == "" {
		displayName = key
	}

	old := m.aggregatedSenders.Peek()
	next := make(map[string]bool, len(old)+1)
	for k, v := range old {
		next[k] = v
	}
	next[key] = true
	m.aggregatedSenders.Set(next)
	m.SavePrefs()
	m.realignSelectionAfterGrouping(msg.ID)

	m.NotifyWithAction(fmt.Sprintf("已聚合「%s」的所有邮件", displayName), "撤销", func() {
		m.UnaggregateSenderKey(key)
	})
}

// UnaggregateSenderByMsg 取消指定邮件发件人的按发件人聚合（同时清理历史兼容键）。
func (m *MailModel) UnaggregateSenderByMsg(msg mail.Message) {
	key := senderAggregateKey(msg.FromName, msg.FromEmail)
	rawName := strings.TrimSpace(msg.FromName)
	lowerName := strings.ToLower(rawName)
	displayName, _ := m.ResolveContactDisplayPeek(msg.FromName, msg.FromEmail)
	if strings.TrimSpace(displayName) == "" {
		displayName = key
	}

	old := m.aggregatedSenders.Peek()
	next := make(map[string]bool, len(old))
	removed := false
	for k, v := range old {
		if k == key || (rawName != "" && (k == rawName || k == lowerName)) {
			removed = true
			continue
		}
		next[k] = v
	}
	if !removed {
		return
	}
	m.aggregatedSenders.Set(next)
	m.SavePrefs()
	m.realignSelectionAfterGrouping(msg.ID)

	m.NotifyWithAction(fmt.Sprintf("已取消「%s」的发件人聚合", displayName), "撤销", func() {
		m.AggregateSenderByMsg(msg)
	})
}

// UnaggregateSenderKey 按存储键移除单个已聚合发件人（供设置页与撤销动作使用）。
func (m *MailModel) UnaggregateSenderKey(key string) {
	cur := m.aggregatedSenders.Peek()
	if !cur[key] {
		return
	}
	cp := make(map[string]bool, len(cur))
	for k, v := range cur {
		if k != key {
			cp[k] = v
		}
	}
	m.aggregatedSenders.Set(cp)
	m.SavePrefs()
	m.ensureSelectionVisible()
}

// ToggleAggregateSender 切换指定邮件发件人的聚合状态。
func (m *MailModel) ToggleAggregateSender(msg mail.Message) {
	if m.IsSenderAggregatedPeek(msg.FromName, msg.FromEmail) {
		m.UnaggregateSenderByMsg(msg)
	} else {
		m.AggregateSenderByMsg(msg)
	}
}

// realignSelectionAfterGrouping 在开关聚合后把列表选中与展开邮件平滑对齐到包含 focusID 的组。
func (m *MailModel) realignSelectionAfterGrouping(focusID string) {
	if focusID == "" {
		m.ensureSelectionVisible()
		return
	}
	for _, g := range m.filteredGroups.Peek() {
		for _, msg := range g.Messages {
			if msg.ID == focusID {
				m.selectedID.Set(g.LeadID)
				m.activeReaderID.Set(g.LeadID)
				return
			}
		}
	}
	m.ensureSelectionVisible()
}

// AggregatedSenderItems 返回当前已开启按发件人聚合的有序展示列表（用于设置页管理）。
func (m *MailModel) AggregatedSenderItems() []AggregatedSenderItem {
	agg := m.aggregatedSenders.Get()
	if len(agg) == 0 {
		return nil
	}
	nameMap := m.contactNameMap.Get()
	out := make([]AggregatedSenderItem, 0, len(agg))
	for k, enabled := range agg {
		if !enabled || strings.TrimSpace(k) == "" {
			continue
		}
		item := AggregatedSenderItem{Key: k}
		if strings.Contains(k, "@") {
			item.Email = k
			if name := nameMap[strings.ToLower(k)]; name != "" {
				item.Name = name
			} else {
				item.Name = k
			}
		} else {
			item.Name = k
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b AggregatedSenderItem) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

// RefreshInbox 触发一次顺滑 360° 图标旋转并复用长连接同步当前视图及常用文件夹。
func (m *MailModel) RefreshInbox() {
	m.clearUnreadSticky()
	m.refreshAngle.Set(m.refreshAngle.Peek() + 360)
	if m.engine == nil || m.isDemoMode.Peek() {
		m.Notify("当前处于演示模式")
		return
	}
	if len(m.accounts.Peek()) == 0 {
		m.Notify("尚未添加邮箱账号，点击「+ 添加邮箱」接入真实邮箱")
		return
	}
	if !m.refreshing.CompareAndSwap(false, true) {
		return
	}
	m.beginGlobalInboxSyncOp()
	scopeSnap := m.activeScope.Peek()
	viewSnap := m.activeView.Peek()
	acctSnap := m.activeAccountID.Peek()
	folderSnap := m.activeFolderID.Peek()
	syncLimitSnap := m.syncLimit.Peek()
	go func() {
		defer m.refreshing.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		var (
			wg        sync.WaitGroup
			n         int
			syncErr   error
			extraDone int
		)
		// 1. 并发流式同步所有账号收件箱（每账号独立超时，互不阻塞）
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, syncErr = m.engine.SyncAllStream(ctx, func() {
				m.reloadFromEngine()
			})
		}()

		// 2. 若当前正停留在子文件夹或快捷角色视图（如已删除/已发送/归档），同步发起并发流式拉取，绝不等慢账号超时
		if scopeSnap == ScopeAccountFolder && acctSnap != "" && folderSnap != "" && folderSnap != "INBOX" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				m.beginFolderSyncOp(acctSnap, folderSnap)
				fCtx, fCancel := context.WithTimeout(ctx, 22*time.Second)
				defer fCancel()
				_, ferr := m.engine.SyncAccount(fCtx, acctSnap, mail.SyncOptions{
					FolderID:   folderSnap,
					MaxResults: syncLimitSnap,
					Priority:   true,
					OnBatch:    func(_ []mail.Message) { m.reloadFromEngine() },
				})
				if ferr == nil {
					extraDone = 1
				}
				m.endFolderSyncOp(acctSnap, folderSnap, ferr == nil)
			}()
		} else if scopeSnap == ScopeQuick {
			if role := quickViewFolderRole(viewSnap); role != "" {
				wg.Add(1)
				go func() {
					defer wg.Done()
					m.beginRoleSyncOp(role)
					var acctIDs []string
					if acctSnap != "" {
						acctIDs = []string{acctSnap}
					}
					rn, rerr := m.engine.SyncRoleStream(ctx, acctIDs, role, syncLimitSnap, func() {
						m.reloadFromEngine()
					})
					if rn > 0 {
						extraDone = rn
					}
					m.endRoleSyncOp(role, rn > 0 || rerr == nil)
				}()
			}
		}

		wg.Wait()
		m.reloadFromEngine()
		m.endGlobalInboxSyncOp(n > 0 || extraDone > 0 || syncErr == nil)
		m.dispatch(func() {
			if n == 0 && extraDone == 0 && syncErr != nil {
				m.Notify("同步失败：" + syncErr.Error())
				return
			}
			if syncErr != nil && n > 0 {
				m.Notify(fmt.Sprintf("已完成 %d 个邮箱同步，部分邮箱超时", n))
				m.flashSidebarConfirm("refresh")
				return
			}
			m.Notify(fmt.Sprintf("已完成 %d 个邮箱同步", max(n, extraDone)))
			m.flashSidebarConfirm("refresh")
		})

		// 只要有账号成功连接，即并发后台预热常用文件夹，绝不因单个慢邮箱超时而放弃其他正常邮箱
		if n > 0 {
			go m.presyncAllAccounts()
		}
	}()
}

// ResolveMessageText 按需获取单封邮件的完整纯文本正文（优先内存字段，外置存储时从 SQLite 透明解压加载）。
func (m *MailModel) ResolveMessageText(msg mail.Message) string {
	if msg.BodyText != "" {
		return msg.BodyText
	}
	if m.engine != nil && (msg.BodyTextRef != "" || msg.ID != "") {
		return m.engine.LoadMessageText(msg)
	}
	return ""
}

// ResolveMessageHTML 按需获取当前阅读邮件的自包含完整 HTML（含 data URI 内嵌图）。
func (m *MailModel) ResolveMessageHTML(msg mail.Message) string {
	if msg.BodyHTML != "" {
		return msg.BodyHTML
	}
	if m.engine != nil && msg.BodyHTMLRef != "" {
		return m.engine.LoadMessageHTML(msg)
	}
	return ""
}

// ResolveMessageHTMLForRender 按需获取用于原生 WebView 渲染的紧凑 HTML（保留内嵌图占位符，避免大图 Base64 膨胀）。
func (m *MailModel) ResolveMessageHTMLForRender(msg mail.Message) string {
	if msg.BodyHTML != "" {
		return msg.BodyHTML
	}
	if m.engine != nil && msg.BodyHTMLRef != "" {
		return m.engine.LoadMessageHTMLForRender(msg)
	}
	return ""
}

func (m *MailModel) presyncAllAccounts() {
	if m.engine == nil {
		return
	}
	if !m.presyncing.CompareAndSwap(false, true) {
		return
	}
	defer m.presyncing.Store(false)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-m.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	var wg sync.WaitGroup
	for _, a := range m.engine.Accounts() {
		acctID := a.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			m.engine.PresyncAccountFolders(ctx, acctID, func(folderID string, syncing bool) {
				m.setSilentFolderSyncing(acctID, folderID, syncing)
			}, func() {
				m.reloadFromEngine()
			})
		}()
	}
	wg.Wait()
	// 后台预同步结束后立即触发一次 GC 并归还空闲物理页给操作系统，保持轻量化常驻水位
	runtime.GC()
	debug.FreeOSMemory()
}

// messageMatchesQuery 本地全字段匹配：覆盖发件人、收件人、抄送、主题、摘要、纯文本正文、附件文件名与账号标签。
func messageMatchesQuery(e mail.Message, q string) bool {
	return mail.MessageMatchesSearchField(e, q, mail.SearchFieldAll)
}

// SetSearchField 切换当前搜索限定范围（全部/发件人/收件人/主题/正文/附件）并立即刷新本地与云端检索。
func (m *MailModel) SetSearchField(field mail.SearchField) {
	norm := mail.NormalizeSearchField(field)
	if m.searchField.Peek() == norm {
		return
	}
	m.searchField.Set(norm)
	m.ensureSelectionVisible()
	if strings.TrimSpace(m.searchQuery.Peek()) != "" {
		m.ScheduleLocalSearch()
		if !m.isDemoMode.Peek() && m.engine != nil {
			m.SearchRemote()
		}
	}
}

// SuggestSearchContacts 根据搜索框当前输入联想匹配的已知联系人（最多 2 条），便于一键精确检索该联系人邮件。
func (m *MailModel) SuggestSearchContacts(rawQuery string) []ContactEntry {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return nil
	}
	contacts := m.knownContacts.Get()
	if len(contacts) == 0 {
		return nil
	}
	var out []ContactEntry
	for _, c := range contacts {
		emailLower := strings.ToLower(strings.TrimSpace(c.Email))
		nameLower := strings.ToLower(strings.TrimSpace(c.Name))
		if emailLower == "" {
			continue
		}
		// 已经输入完整邮箱地址时不再冗余弹出同一联系人的建议
		if q == emailLower {
			return nil
		}
		if strings.Contains(nameLower, q) || strings.Contains(emailLower, q) {
			out = append(out, c)
			if len(out) >= 2 {
				break
			}
		}
	}
	return out
}

// ApplySearchContactSuggestion 点击匹配联系人快捷项：填入其邮箱地址并立即触发本地与云端检索。
func (m *MailModel) ApplySearchContactSuggestion(email string) {
	em := strings.TrimSpace(email)
	if em == "" {
		return
	}
	switch m.searchField.Peek() {
	case mail.SearchFieldSubject, mail.SearchFieldBody, mail.SearchFieldAttachment:
		m.searchField.Set(mail.SearchFieldAll)
	}
	m.searchQuery.Set(em)
	m.ScheduleLocalSearch()
	if !m.isDemoMode.Peek() && m.engine != nil {
		m.SearchRemote()
	}
}

// ScheduleLocalSearch 使用本地 SQLite FTS5 trigram 全文索引检索外置压缩正文与元数据：
// 真机窗口下走 35ms 轻量防抖 + 后台查询 + win.Update 批处理提交，打字 0.0ms 零阻塞；
// 无窗口测试态直接同步更新，避免异步写信号触发 OwnedWrites。
func (m *MailModel) ScheduleLocalSearch() {
	rawQ := strings.TrimSpace(m.searchQuery.Peek())
	qLower := strings.ToLower(rawQ)
	field := mail.NormalizeSearchField(m.searchField.Peek())

	m.localSearchMu.Lock()
	if m.localSearchTimer != nil {
		m.localSearchTimer.Stop()
		m.localSearchTimer = nil
	}
	if m.localSearchCancel != nil {
		m.localSearchCancel()
		m.localSearchCancel = nil
	}
	m.localSearchSeq++
	seq := m.localSearchSeq
	m.localSearchMu.Unlock()

	if qLower == "" || m.engine == nil || m.isDemoMode.Peek() {
		if m.localSearchQuery.Peek() != "" || m.localSearchField.Peek() != mail.SearchFieldAll {
			m.localSearchQuery.Set("")
			m.localSearchField.Set(mail.SearchFieldAll)
			m.localSearchHits.Set(map[string]bool{})
			m.localSearchExcerpts.Set(map[string]string{})
		}
		return
	}

	runQuery := func(ctx context.Context) (map[string]bool, map[string]string) {
		hits, excerpts, err := m.engine.LocalSearchHitsWithExcerptsByField(ctx, rawQ, field)
		if err != nil {
			return map[string]bool{}, map[string]string{}
		}
		return hits, excerpts
	}

	if m.win == nil {
		hits, excerpts := runQuery(context.Background())
		m.localSearchQuery.Set(qLower)
		m.localSearchField.Set(field)
		m.localSearchHits.Set(hits)
		m.localSearchExcerpts.Set(excerpts)
		return
	}

	m.localSearchMu.Lock()
	if m.localSearchSeq != seq {
		m.localSearchMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.localSearchCancel = cancel
	m.localSearchTimer = time.AfterFunc(35*time.Millisecond, func() {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.localSearchMu.Lock()
		stale := m.localSearchSeq != seq
		m.localSearchMu.Unlock()
		if stale {
			return
		}
		defer cancel()
		hits, excerpts := runQuery(ctx)
		if ctx.Err() != nil {
			return
		}
		m.dispatch(func() {
			m.localSearchMu.Lock()
			stillCurrent := m.localSearchSeq == seq
			m.localSearchMu.Unlock()
			if !stillCurrent || strings.ToLower(strings.TrimSpace(m.searchQuery.Peek())) != qLower ||
				mail.NormalizeSearchField(m.searchField.Peek()) != field {
				return
			}
			m.localSearchQuery.Set(qLower)
			m.localSearchField.Set(field)
			m.localSearchHits.Set(hits)
			m.localSearchExcerpts.Set(excerpts)
		})
	})
	m.localSearchMu.Unlock()
}

// searchExcerptFor 响应式读取外置正文或远端检索返回的命中上下文摘要，供列表第 3 行高亮展示。
func (m *MailModel) searchExcerptFor(msgID, rawQuery string, field mail.SearchField) string {
	if msgID == "" {
		return ""
	}
	qLower := strings.ToLower(strings.TrimSpace(rawQuery))
	if qLower == "" {
		return ""
	}
	f := mail.NormalizeSearchField(field)
	if f != mail.SearchFieldAll && f != mail.SearchFieldBody {
		return ""
	}
	if m.localSearchQuery.Get() == qLower && mail.NormalizeSearchField(m.localSearchField.Get()) == f {
		if ex := m.localSearchExcerpts.Get()[msgID]; ex != "" {
			return ex
		}
	}
	if m.remoteSearchQuery.Get() == qLower && mail.NormalizeSearchField(m.remoteSearchField.Get()) == f {
		if ex := m.remoteSearchExcerpts.Get()[msgID]; ex != "" {
			return ex
		}
	}
	return ""
}

// ScheduleContactLocalSearch 为联系人往来邮件弹窗提供本地 SQLite FTS5 正文检索支持。
func (m *MailModel) ScheduleContactLocalSearch() {
	rawQ := strings.TrimSpace(m.contactDialogSearch.Peek())
	qLower := strings.ToLower(rawQ)

	m.contactSearchMu.Lock()
	if m.contactSearchTimer != nil {
		m.contactSearchTimer.Stop()
		m.contactSearchTimer = nil
	}
	if m.contactSearchCancel != nil {
		m.contactSearchCancel()
		m.contactSearchCancel = nil
	}
	m.contactSearchSeq++
	seq := m.contactSearchSeq
	m.contactSearchMu.Unlock()

	if qLower == "" || m.engine == nil || m.isDemoMode.Peek() {
		if m.contactSearchQuery.Peek() != "" {
			m.contactSearchQuery.Set("")
			m.contactSearchHits.Set(map[string]bool{})
		}
		return
	}

	runQuery := func(ctx context.Context) map[string]bool {
		hits, err := m.engine.LocalSearchHits(ctx, rawQ)
		if err != nil {
			return map[string]bool{}
		}
		return hits
	}

	if m.win == nil {
		hits := runQuery(context.Background())
		m.contactSearchQuery.Set(qLower)
		m.contactSearchHits.Set(hits)
		return
	}

	m.contactSearchMu.Lock()
	if m.contactSearchSeq != seq {
		m.contactSearchMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.contactSearchCancel = cancel
	m.contactSearchTimer = time.AfterFunc(35*time.Millisecond, func() {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.contactSearchMu.Lock()
		stale := m.contactSearchSeq != seq
		m.contactSearchMu.Unlock()
		if stale {
			return
		}
		defer cancel()
		hits := runQuery(ctx)
		if ctx.Err() != nil {
			return
		}
		m.dispatch(func() {
			m.contactSearchMu.Lock()
			stillCurrent := m.contactSearchSeq == seq
			m.contactSearchMu.Unlock()
			if !stillCurrent || strings.ToLower(strings.TrimSpace(m.contactDialogSearch.Peek())) != qLower {
				return
			}
			m.contactSearchQuery.Set(qLower)
			m.contactSearchHits.Set(hits)
		})
	})
	m.contactSearchMu.Unlock()
}

// ScheduleRemoteSearch 在搜索框内容变化时做 260ms 防抖自动触发云端搜索；清空时立即取消在途搜索并复位。
func (m *MailModel) ScheduleRemoteSearch() {
	q := strings.TrimSpace(m.searchQuery.Peek())
	m.searchOpMu.Lock()
	if m.searchDebounceTimer != nil {
		m.searchDebounceTimer.Stop()
		m.searchDebounceTimer = nil
	}
	if q == "" {
		if m.searchOpCancel != nil {
			m.searchOpCancel()
			m.searchOpCancel = nil
		}
		m.searchOpSeq++
		m.searchOpMu.Unlock()
		m.remoteSearchBusy.Set(false)
		m.remoteSearchQuery.Set("")
		m.remoteSearchField.Set(mail.SearchFieldAll)
		m.remoteSearchHits.Set(map[string]bool{})
		m.remoteSearchExcerpts.Set(map[string]string{})
		if m.searchField.Peek() != mail.SearchFieldAll {
			m.searchField.Set(mail.SearchFieldAll)
		}
		return
	}
	// 纯 ASCII 至少 2 个字符才自动搜云端；中文等非 ASCII 1 个字符起即自动触发
	runeCount := len([]rune(q))
	hasNonASCII := false
	for _, r := range q {
		if r > 0x7F {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII && runeCount < 2 {
		m.searchOpMu.Unlock()
		return
	}
	if m.engine == nil || m.isDemoMode.Peek() || m.win == nil {
		m.searchOpMu.Unlock()
		return
	}
	expected := q
	m.searchDebounceTimer = time.AfterFunc(260*time.Millisecond, func() {
		m.dispatch(func() {
			if strings.TrimSpace(m.searchQuery.Peek()) == expected {
				m.searchRemoteInternal(false)
			}
		})
	})
	m.searchOpMu.Unlock()
}

// SearchRemote 在按回车或点击重试时立即并发向远端 IMAP 执行全字段、多目录检索并合并结果。
func (m *MailModel) SearchRemote() {
	m.searchRemoteInternal(true)
}

func (m *MailModel) searchRemoteInternal(manual bool) {
	q := strings.TrimSpace(m.searchQuery.Peek())
	if q == "" || m.engine == nil || m.isDemoMode.Peek() {
		return
	}
	m.searchOpMu.Lock()
	if m.searchDebounceTimer != nil {
		m.searchDebounceTimer.Stop()
		m.searchDebounceTimer = nil
	}
	if m.searchOpCancel != nil {
		m.searchOpCancel()
		m.searchOpCancel = nil
	}
	m.searchOpSeq++
	seq := m.searchOpSeq
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	m.searchOpCancel = cancel
	m.searchOpMu.Unlock()

	isCurrent := func() bool {
		m.searchOpMu.Lock()
		ok := m.searchOpSeq == seq
		m.searchOpMu.Unlock()
		return ok
	}

	allAccts := m.engine.Accounts()
	activeAcctID := strings.TrimSpace(m.activeAccountID.Peek())
	targetAccts := make([]mail.AccountConfig, 0, len(allAccts))
	for _, a := range allAccts {
		if activeAcctID == "" || a.ID == activeAcctID {
			targetAccts = append(targetAccts, a)
		}
	}
	if len(targetAccts) == 0 {
		cancel()
		return
	}

	folderID := ""
	if m.activeScope.Peek() == ScopeAccountFolder {
		folderID = strings.TrimSpace(m.activeFolderID.Peek())
	}

	qLower := strings.ToLower(q)
	field := mail.NormalizeSearchField(m.searchField.Peek())
	m.remoteSearchBusy.Set(true)
	m.syncStatus.Set("正在云端搜索…")

	go func() {
		defer cancel()
		var (
			mu         sync.Mutex
			wg         sync.WaitGroup
			hitSet     = make(map[string]bool)
			excerptSet = make(map[string]string)
			totalFound int
		)
		wantExcerpt := field == mail.SearchFieldAll || field == mail.SearchFieldBody
		publishBatch := func(batch []mail.Message) {
			if len(batch) == 0 || !isCurrent() {
				return
			}
			mu.Lock()
			added := 0
			excerptUpdated := false
			for _, e := range batch {
				if !hitSet[e.ID] {
					hitSet[e.ID] = true
					totalFound++
					added++
				}
				if wantExcerpt && excerptSet[e.ID] == "" {
					if ex, ok := mail.ExtractSearchExcerpt(e.BodyText, q); ok {
						excerptSet[e.ID] = ex
						excerptUpdated = true
					} else if e.BodyHTML != "" {
						if ex, ok := mail.ExtractSearchExcerpt(mail.HTMLToPlainText(e.BodyHTML), q); ok {
							excerptSet[e.ID] = ex
							excerptUpdated = true
						}
					}
				}
			}
			if added == 0 && !excerptUpdated {
				mu.Unlock()
				return
			}
			snapHits := make(map[string]bool, len(hitSet))
			for k, v := range hitSet {
				snapHits[k] = v
			}
			snapExcerpts := make(map[string]string, len(excerptSet))
			for k, v := range excerptSet {
				snapExcerpts[k] = v
			}
			mu.Unlock()

			// 每批远端命中经 reloadFromEngine 的版本防回滚通道同步列表，避免旧快照覆盖乐观已读/删信操作
			m.reloadFromEngine()
			m.dispatch(func() {
				if !isCurrent() {
					return
				}
				m.remoteSearchQuery.Set(qLower)
				m.remoteSearchField.Set(field)
				m.remoteSearchHits.Set(snapHits)
				m.remoteSearchExcerpts.Set(snapExcerpts)
				m.ensureSelectionVisible()
			})
		}

		for _, acct := range targetAccts {
			acct := acct
			wg.Add(1)
			go func() {
				defer wg.Done()
				// 每个账号独立限时，防止个别海外或慢速邮局拖慢整体搜索结束
				acctCtx, acctCancel := context.WithTimeout(ctx, 22*time.Second)
				defer acctCancel()
				msgs, err := m.engine.SearchAccountStreamWithField(acctCtx, acct.ID, folderID, q, field, 30, publishBatch)
				if err != nil || len(msgs) == 0 {
					return
				}
				publishBatch(msgs)
			}()
		}
		wg.Wait()
		if !isCurrent() {
			return
		}

		mu.Lock()
		finalHits := make(map[string]bool, len(hitSet))
		for k, v := range hitSet {
			finalHits[k] = v
		}
		finalExcerpts := make(map[string]string, len(excerptSet))
		for k, v := range excerptSet {
			finalExcerpts[k] = v
		}
		foundCount := totalFound
		mu.Unlock()

		if foundCount > 0 {
			m.reloadFromEngine()
		}
		m.dispatch(func() {
			if !isCurrent() {
				return
			}
			m.remoteSearchBusy.Set(false)
			m.syncStatus.Set("")
			m.remoteSearchQuery.Set(qLower)
			m.remoteSearchField.Set(field)
			m.remoteSearchHits.Set(finalHits)
			m.remoteSearchExcerpts.Set(finalExcerpts)
			if foundCount > 0 {
				m.ScheduleLocalSearch()
			}
			m.ensureSelectionVisible()
			if manual {
				if foundCount > 0 {
					m.Notify(fmt.Sprintf("云端找到 %d 封匹配邮件", foundCount))
				} else if len(m.filteredMessages.Peek()) == 0 {
					m.Notify("云端未找到包含「" + q + "」的邮件")
				}
			}
		})
	}()
}

func (m *MailModel) reloadFromEngine() {
	if m.engine == nil || m.demoLocked {
		return
	}
	gen := m.reloadGen.Add(1)
	engVer := m.engine.DataVersion()
	accts := m.engine.Accounts()
	msgs := m.engine.AllMessages()
	rules := m.engine.Rules("")
	contactsList, deletedContacts := m.loadContactsSnapshotFromEngine()
	folders := make(map[string][]mail.Folder, len(accts))
	for _, a := range accts {
		folders[a.ID] = m.engine.FoldersFor(a.ID)
	}
	m.dispatch(func() {
		// 拒绝乱序到达的旧快照或低于当前引擎数据版本的过期快照，防止回滚用户的乐观标已读/星标操作
		if gen < m.lastAppliedReloadGen {
			return
		}
		if engVer > 0 && m.lastEngineVersion > 0 && engVer < m.lastEngineVersion {
			return
		}
		if curVer := m.engine.DataVersion(); engVer > 0 && curVer > engVer && gen < m.reloadGen.Load() {
			return
		}
		m.lastAppliedReloadGen = gen
		if engVer > m.lastEngineVersion {
			m.lastEngineVersion = engVer
		}
		if !autoMoveRulesEqual(m.autoRules.Peek(), rules) {
			m.autoRules.Set(rules)
		}
		m.applyContactsSnapshot(contactsList, deletedContacts)
		if len(accts) == 0 {
			if m.isDemoMode.Peek() {
				m.isDemoMode.Set(false)
				m.refreshBgSnapshot()
			}
			if len(m.accounts.Peek()) > 0 {
				m.accounts.Set(nil)
			}
			if len(m.messages.Peek()) > 0 {
				m.messages.Set(nil)
			}
			if len(m.foldersByAcct.Peek()) > 0 {
				m.foldersByAcct.Set(map[string][]mail.Folder{})
			}
			if m.selectedID.Peek() != "" {
				m.selectedID.Set("")
			}
			return
		}
		wasDemo := m.isDemoMode.Peek()
		if wasDemo {
			m.isDemoMode.Set(false)
			m.refreshBgSnapshot()
		}
		acctsChanged := !accountsEqual(m.accounts.Peek(), accts)
		if acctsChanged {
			m.accounts.Set(accts)
		}
		foldersChanged := !foldersMapEqual(m.foldersByAcct.Peek(), folders)
		if foldersChanged {
			m.foldersByAcct.Set(folders)
		}
		msgsChanged := !messagesEqual(m.messages.Peek(), msgs)
		if msgsChanged {
			m.messages.Set(msgs)
		}
		m.rescheduleSnoozeTimer()
		if curSigAcct := m.sigEditAccountID.Peek(); curSigAcct == "" || !hasAccountID(accts, curSigAcct) {
			m.SelectSignatureAccount(accts[0].ID)
		}
		if wasDemo {
			exp := map[string]bool{accts[0].ID: true}
			m.expandedAcct.Set(exp)
			m.composeFromID.Set(accts[0].ID)
			m.activeAccountID.Set("")
			m.activeView.Set(ViewAllInbox)
			if len(msgs) > 0 {
				m.selectedID.Set(msgs[0].ID)
			}
			if loadSavedAIKeyFor(m.engine.Store(), m.aiProvider.Peek(), m.aiBaseURL.Peek(), true) != "" {
				m.aiKeyConfigured.Set(true)
			} else if isLocalAIBaseURL(m.aiBaseURL.Peek()) && strings.TrimSpace(m.aiModel.Peek()) != "" {
				m.aiKeyConfigured.Set(true)
			}
		} else if msgsChanged || foldersChanged {
			m.ensureSelectionVisible()
		}
		// 后台同步或历史翻页完成后实时对齐当前目录的分页状态，确保底部「加载更早邮件」按钮立即可见
		m.syncCurrentFolderPageState()
	})
}

// beginIMAPOp 取消旧的在途邮箱验证/保存操作，分配新的操作代数与可取消上下文。
func (m *MailModel) beginIMAPOp(timeout time.Duration) (uint64, context.Context, context.CancelFunc) {
	m.imapOpMu.Lock()
	if m.imapOpCancel != nil {
		m.imapOpCancel()
		m.imapOpCancel = nil
	}
	m.imapOpSeq++
	seq := m.imapOpSeq
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.imapOpCancel = cancel
	m.imapOpMu.Unlock()
	return seq, ctx, cancel
}

func (m *MailModel) isCurrentIMAPOp(seq uint64) bool {
	m.imapOpMu.Lock()
	ok := m.imapOpSeq == seq
	m.imapOpMu.Unlock()
	return ok
}

// cancelPendingIMAPOp 立即取消在途的邮箱验证/保存请求，并重置所有繁忙态与按钮状态机。
func (m *MailModel) cancelPendingIMAPOp() {
	m.imapOpMu.Lock()
	if m.imapOpCancel != nil {
		m.imapOpCancel()
		m.imapOpCancel = nil
	}
	m.imapOpSeq++
	m.imapOpMu.Unlock()
	m.imapBusy.Set(false)
	m.imapTesting.Set(false)
	m.imapTestState.Set(ActionIdle)
	m.imapSaveState.Set(ActionIdle)
	m.imapAddState.Set(ActionIdle)
	m.oauthReauthState.Set(ActionIdle)
	m.imapPendingHint.Set("")
	m.imapError.Set("")
	m.imapSuccess.Set("")
}

// startIMAPCountdown 在邮箱验证/保存/测试期间展示实时进度提示与剩余超时倒计时，
// 仅在本次请求生命周期内运行，完成、超时或用户点击取消后立即停止，空闲零 CPU。
func (m *MailModel) startIMAPCountdown(seq uint64, ctx context.Context, actionText string, timeout time.Duration) {
	secs := int((timeout + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	m.imapPendingHint.Set(fmt.Sprintf("%s（剩余 %d 秒超时）…", actionText, secs))
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(timeout)
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				rem := time.Until(deadline)
				if rem <= 0 {
					return
				}
				leftSecs := int((rem + time.Second - 1) / time.Second)
				if leftSecs < 1 {
					leftSecs = 1
				}
				msg := fmt.Sprintf("%s（剩余 %d 秒超时）…", actionText, leftSecs)
				m.dispatch(func() {
					if m.isCurrentIMAPOp(seq) && (m.imapBusy.Peek() || m.imapTesting.Peek()) {
						m.imapPendingHint.Set(msg)
					}
				})
			}
		}
	}()
}

// OpenSettingsTab 打开设置弹窗并定位到指定分类（tabID 为空时保持当前分类）。
func (m *MailModel) OpenSettingsTab(tabID string) {
	if m.manageAccountsOpen.Peek() {
		m.CloseManageAccounts()
	}
	if tabID != "" {
		m.SelectSettingsTab(tabID)
	}
	m.settingsOpen.Set(true)
}

// OpenCheckForUpdates 打开「设置 → 关于」并立即触发一次更新检查（若已在检查或下载中则直接展示当前进度）。
func (m *MailModel) OpenCheckForUpdates() {
	m.OpenSettingsTab("about")
	if !m.checkingUpdateSig.Peek() && !m.updateDownloadingSig.Peek() {
		m.checkUpdate()
	}
}

// OpenAddAccount 打开邮箱账号管理弹窗并直接进入添加新账号表单。
func (m *MailModel) OpenAddAccount() {
	if m.settingsOpen.Peek() {
		m.CloseSettings()
	}
	m.StartAddAccount(mail.ProviderGmail)
	m.manageAccountsOpen.Set(true)
}

// ToggleSelectedStar 切换当前选中邮件的红旗标星状态。
func (m *MailModel) ToggleSelectedStar() {
	if cur := m.selectedMessage.Peek(); cur != nil {
		m.ToggleStar(cur.ID)
	}
}

// ToggleSelectedRead 切换当前选中邮件的已读/未读状态。
func (m *MailModel) ToggleSelectedRead() {
	if cur := m.selectedMessage.Peek(); cur != nil {
		m.ToggleReadByID(*cur)
	}
}

// ArchiveSelected 将当前选中邮件（或已多选邮件）移入归档。
func (m *MailModel) ArchiveSelected() {
	if cur := m.selectedMessage.Peek(); cur != nil {
		m.ArchiveMessages(*cur)
	}
}

// DeleteSelected 将当前选中邮件（或已多选邮件）移入已删除。
func (m *MailModel) DeleteSelected() {
	if m.hasBlockingModalOpen() {
		return
	}
	if cur := m.selectedMessage.Peek(); cur != nil {
		m.DeleteMessages(*cur)
		return
	}
	if batch := m.SelectedBatchMessages(); len(batch) > 0 {
		m.DeleteMessages(batch[0])
	}
}

// CloseSettings 关闭设置弹窗，并复位邮箱账号页内编辑态、AI 密钥明文草稿与在途验证请求。
func (m *MailModel) CloseSettings() {
	m.cancelPendingProxyTest()
	m.clearAIKeyDraft()
	if m.settingsAccountsMode.Peek() != "" {
		m.cancelPendingIMAPOp()
		m.settingsAccountsMode.Set("")
	}
	m.settingsOpen.Set(false)
}

// SelectSettingsTab 切换设置页分类，离开邮箱账号或 AI 设置页时自动复位敏感表单状态。
func (m *MailModel) SelectSettingsTab(tabID string) {
	if tabID != "ai" {
		m.clearAIKeyDraft()
	}
	if m.settingsAccountsMode.Peek() != "" {
		m.cancelPendingIMAPOp()
		m.settingsAccountsMode.Set("")
	}
	m.settingsTab.Set(tabID)
	if tabID == "storage" {
		m.RefreshLocalStorageStats()
	}
}

// CloseManageAccounts 关闭邮箱管理弹窗并取消任何未完成的验证或保存请求。
func (m *MailModel) CloseManageAccounts() {
	m.cancelPendingIMAPOp()
	m.manageAccountsOpen.Set(false)
}

// OpenManageAccounts 打开双栏邮箱账号管理大弹窗：已有账号默认选中第一个进入编辑态，无账号时直接进入新建态。
func (m *MailModel) OpenManageAccounts() {
	if m.settingsOpen.Peek() {
		m.CloseSettings()
	}
	m.cancelPendingIMAPOp()
	if !m.isDemoMode.Peek() {
		if accts := m.accounts.Peek(); len(accts) > 0 {
			m.SelectManageAccount(accts[0].ID)
			m.manageAccountsOpen.Set(true)
			return
		}
	}
	m.StartAddAccount(mail.ProviderGmail)
	m.manageAccountsOpen.Set(true)
}

// SelectManageAccount 在账号管理左侧列表中选中已有账号，右侧立即填充其完整配置供编辑。
func (m *MailModel) SelectManageAccount(acctID string) {
	m.cancelPendingIMAPOp()
	for _, a := range m.accounts.Peek() {
		if a.ID == acctID {
			m.manageSelectedID.Set(a.ID)
			m.addProviderType.Set(a.Provider)
			m.imapEmail.Set(a.Email)
			m.imapPassword.Set("") // 留空表示保持系统钥匙串中的原授权码不变
			m.imapDisplayName.Set(a.DisplayName)
			m.imapLabel.Set(a.Label)
			m.imapColorHex.Set(a.ColorHex)
			m.imapIsDefault.Set(a.IsDefault)
			mail.ApplyPreset(&a)
			m.imapTLS.Set(a.IMAPTLS)
			m.imapHost.Set(a.IMAPHost)
			m.imapPort.Set(strconv.Itoa(a.IMAPPort))
			m.smtpTLS.Set(a.SMTPTLS)
			m.smtpHost.Set(a.SMTPHost)
			m.smtpPort.Set(strconv.Itoa(a.SMTPPort))
			m.imapAdvancedOpen.Set(a.Provider != mail.ProviderOutlook)
			if a.Provider == mail.ProviderOutlook {
				var st *store.Store
				if m.engine != nil {
					st = m.engine.Store()
				}
				var meta mail.AccountOAuthMeta
				if m.engine != nil {
					meta = m.engine.LoadAccountOAuthMeta(a.ID)
				}
				cid, tid := mail.ResolveMicrosoftClientConfig(st, meta.ClientID, meta.TenantID)
				m.oauthClientID.Set(cid)
				if strings.EqualFold(tid, mail.DefaultMicrosoftTenantID) {
					m.oauthTenantID.Set("")
				} else {
					m.oauthTenantID.Set(tid)
				}
				if meta.HasRefreshToken {
					m.oauthStatusText.Set("已通过 Microsoft OAuth2 授权 · 令牌加密存于本地保险箱并自动刷新")
				} else {
					m.oauthStatusText.Set("未检测到刷新令牌，如收发异常请点击右侧「重新授权登录」")
				}
			} else {
				m.oauthStatusText.Set("")
			}
			return
		}
	}
}

// StartAddAccount 点击左侧「+」按钮：切换右侧为添加新邮箱账号配置表单并彻底重置状态。
func (m *MailModel) StartAddAccount(pt mail.ProviderType) {
	m.cancelPendingIMAPOp()
	m.manageSelectedID.Set("")
	m.imapEmail.Set("")
	m.imapPassword.Set("")
	m.imapDisplayName.Set("")
	m.imapIsDefault.Set(false)
	m.SelectAddProvider(pt)
}

// SelectAddProvider 切换添加邮箱向导的服务商标签，取消旧请求、重置表单输入与按钮状态，并填入标准服务器参数。
func (m *MailModel) SelectAddProvider(pt mail.ProviderType) {
	m.cancelPendingIMAPOp()
	m.addProviderType.Set(pt)
	m.imapEmail.Set("")
	m.imapPassword.Set("")
	m.imapDisplayName.Set("")
	preset := mail.PresetByType(pt)
	if pt == mail.ProviderIMAP {
		m.imapLabel.Set("")
	} else {
		m.imapLabel.Set(preset.ShortLabel)
	}
	m.imapColorHex.Set(preset.ColorHex)
	m.imapTLS.Set(preset.IMAPTLS)
	m.imapHost.Set(preset.IMAPHost)
	if preset.IMAPPort > 0 {
		m.imapPort.Set(strconv.Itoa(preset.IMAPPort))
	} else {
		m.imapPort.Set("993")
	}
	m.smtpTLS.Set(preset.SMTPTLS)
	m.smtpHost.Set(preset.SMTPHost)
	if preset.SMTPPort > 0 {
		m.smtpPort.Set(strconv.Itoa(preset.SMTPPort))
	} else {
		m.smtpPort.Set("465")
	}
	if pt == mail.ProviderOutlook {
		var st *store.Store
		if m.engine != nil {
			st = m.engine.Store()
		}
		cid, tid := mail.ResolveMicrosoftClientConfig(st, "", "")
		m.oauthClientID.Set(cid)
		if strings.EqualFold(tid, mail.DefaultMicrosoftTenantID) {
			m.oauthTenantID.Set("")
		} else {
			m.oauthTenantID.Set(tid)
		}
		m.oauthGuideOpen.Set(false)
		m.imapAdvancedOpen.Set(false)
	} else {
		m.imapAdvancedOpen.Set(true)
	}
}

// 添加、保存和测试共用同一份表单快照，避免测试与实际连接的加密方式不一致。
func (m *MailModel) accountFormConfig() (mail.AccountConfig, bool) {
	cfg := mail.AccountConfig{
		ID:          strings.TrimSpace(m.manageSelectedID.Peek()),
		Provider:    m.addProviderType.Peek(),
		Email:       strings.TrimSpace(m.imapEmail.Peek()),
		DisplayName: strings.TrimSpace(m.imapDisplayName.Peek()),
		Label:       strings.TrimSpace(m.imapLabel.Peek()),
		ColorHex:    strings.TrimSpace(m.imapColorHex.Peek()),
		IsDefault:   m.imapIsDefault.Peek(),
		IMAPHost:    strings.TrimSpace(m.imapHost.Peek()),
		SMTPHost:    strings.TrimSpace(m.smtpHost.Peek()),
		IMAPTLS:     m.imapTLS.Peek(),
		SMTPTLS:     m.smtpTLS.Peek(),
		SMTPModeSet: m.addProviderType.Peek() == mail.ProviderIMAP,
	}
	for _, field := range []struct {
		name, value string
		port        *int
	}{
		{"IMAP", m.imapPort.Peek(), &cfg.IMAPPort},
		{"SMTP", m.smtpPort.Peek(), &cfg.SMTPPort},
	} {
		if raw := strings.TrimSpace(field.value); raw != "" {
			port, err := strconv.Atoi(raw)
			if err != nil || port < 1 || port > 65535 {
				m.imapError.Set(field.name + " 端口应为 1 到 65535 之间的整数")
				return mail.AccountConfig{}, false
			}
			*field.port = port
		}
	}
	mail.ApplyPreset(&cfg)
	return cfg, true
}

// SubmitIMAPAccount 校验连接并添加新邮箱账号（Gmail / QQ / 163 / iCloud / 自定义 IMAP）。
func (m *MailModel) SubmitIMAPAccount() {
	if m.imapBusy.Peek() || m.engine == nil {
		return
	}
	cfg, ok := m.accountFormConfig()
	if !ok {
		return
	}
	pass := strings.TrimSpace(m.imapPassword.Peek())
	if cfg.Email == "" || pass == "" {
		m.imapError.Set("请填写完整的邮箱地址和授权码 / 密码")
		m.flashActionState(m.imapAddState, ActionError, 1800*time.Millisecond)
		return
	}

	const verifyTimeout = 22 * time.Second
	seq, ctx, cancel := m.beginIMAPOp(verifyTimeout)
	m.imapBusy.Set(true)
	m.imapAddState.Set(ActionPending)
	m.imapError.Set("")
	m.imapSuccess.Set("")
	m.startIMAPCountdown(seq, ctx, fmt.Sprintf("正在连接 %s:%d 验证账号", cfg.IMAPHost, cfg.IMAPPort), verifyTimeout)

	go func() {
		defer cancel()
		acct, err := m.engine.AddIMAPAccount(ctx, cfg, pass)
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 添加账号 %s (%s:%d) 失败: %s", cfg.Email, cfg.IMAPHost, cfg.IMAPPort, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				m.imapBusy.Set(false)
				m.imapPendingHint.Set("")
				m.imapError.Set(err.Error())
				m.flashActionState(m.imapAddState, ActionError, 2400*time.Millisecond)
			})
			return
		}
		// 验证通过后立刻刷新账号列表并保留当前弹窗，清空输入框方便继续添加其他邮箱
		m.reloadFromEngine()
		m.dispatch(func() {
			if !m.isCurrentIMAPOp(seq) {
				return
			}
			prevExp := m.expandedAcct.Peek()
			exp := make(map[string]bool, len(prevExp)+1)
			for k, v := range prevExp {
				exp[k] = v
			}
			exp[acct.ID] = true
			m.expandedAcct.Set(exp)
			m.imapEmail.Set("")
			m.imapPassword.Set("")
			m.imapDisplayName.Set("")
			m.imapBusy.Set(false)
			m.imapPendingHint.Set("")
			m.imapSuccess.Set("已添加 " + acct.Email + "，正在后台同步，可继续添加其他邮箱")
			m.flashActionState(m.imapAddState, ActionSuccess, 1800*time.Millisecond)
			m.Notify("已添加邮箱 " + acct.Email + "，正在后台同步")
		})
		m.beginSyncOp()
		syncCtx, syncCancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer syncCancel()
		_, syncErr := m.engine.SyncAccount(syncCtx, acct.ID, mail.SyncOptions{
			FolderID:   "INBOX",
			MaxResults: 28,
			OnBatch: func(_ []mail.Message) {
				m.reloadFromEngine()
			},
		})
		m.reloadFromEngine()
		m.endSyncOp(syncErr == nil)
		go m.presyncAllAccounts()
	}()
}

// CopyMicrosoftRedirectURI 将 Microsoft Entra 桌面端回环回调地址 http://localhost 复制到剪贴板。
func (m *MailModel) CopyMicrosoftRedirectURI() {
	mygo.Clipboard.WriteText("http://localhost")
	m.Notify("已复制重定向 URI：http://localhost")
}

// StartMicrosoftOAuthLogin 启动浏览器 OAuth2（PKCE）登录并添加 Outlook / Microsoft 365 邮箱账号。
func (m *MailModel) StartMicrosoftOAuthLogin() {
	if m.imapBusy.Peek() || m.engine == nil {
		return
	}
	cfg, ok := m.accountFormConfig()
	if !ok {
		return
	}
	cfg.Provider = mail.ProviderOutlook

	st := m.engine.Store()
	rawClientID := strings.TrimSpace(m.oauthClientID.Peek())
	rawTenant := strings.TrimSpace(m.oauthTenantID.Peek())
	clientID, resolvedTenant := mail.ResolveMicrosoftClientConfig(st, rawClientID, rawTenant)
	if clientID == "" {
		m.imapError.Set("请先填写 Microsoft Client ID（可点击上方「如何获取」按指引免费创建并复用）")
		m.flashActionState(m.imapAddState, ActionError, 2200*time.Millisecond)
		return
	}
	tenant, err := mail.NormalizeMicrosoftTenant(resolvedTenant)
	if err != nil {
		m.imapError.Set(err.Error())
		m.flashActionState(m.imapAddState, ActionError, 2200*time.Millisecond)
		return
	}
	if st != nil && rawClientID != "" {
		_ = st.SaveMicrosoftOAuthClient(clientID, rawTenant)
	}

	const authTimeout = 3 * time.Minute
	seq, ctx, cancel := m.beginIMAPOp(authTimeout)
	m.imapBusy.Set(true)
	m.imapAddState.Set(ActionPending)
	m.imapError.Set("")
	m.imapSuccess.Set("")
	m.startIMAPCountdown(seq, ctx, "请在已打开的浏览器中登录并授权微软账号", authTimeout)

	authFn := m.onAuthorizeMicrosoft
	if authFn == nil {
		authFn = mail.AuthorizeMicrosoft
	}
	hintEmail := strings.TrimSpace(cfg.Email)
	userCustomizedSMTP := cfg.SMTPHost != "" && !strings.EqualFold(cfg.SMTPHost, "smtp-mail.outlook.com")

	go func() {
		defer cancel()
		res, err := authFn(ctx, mail.MicrosoftAuthRequest{
			ClientID:  clientID,
			TenantID:  tenant,
			LoginHint: hintEmail,
			OpenBrowser: func(authURL string) error {
				return mygo.Shell.OpenExternal(authURL)
			},
		})
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 微软 OAuth2 授权失败: %s", applog.Sanitize(err.Error()))
			m.dispatch(func() {
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				m.imapBusy.Set(false)
				m.imapPendingHint.Set("")
				m.imapError.Set(err.Error())
				m.flashActionState(m.imapAddState, ActionError, 2400*time.Millisecond)
			})
			return
		}

		if strings.TrimSpace(res.Email) != "" {
			cfg.Email = strings.TrimSpace(res.Email)
			cfg.Username = cfg.Email
		}
		if strings.TrimSpace(cfg.DisplayName) == "" && strings.TrimSpace(res.DisplayName) != "" {
			cfg.DisplayName = strings.TrimSpace(res.DisplayName)
		}
		if !userCustomizedSMTP {
			cfg.SMTPHost = mail.DefaultOutlookSMTPHost(cfg.Email, res.TokenTenantID)
		}

		m.dispatch(func() {
			if m.isCurrentIMAPOp(seq) {
				m.imapPendingHint.Set("微软授权成功，正在验证 IMAP 连接…")
			}
		})

		verifyCtx, verifyCancel := context.WithTimeout(ctx, 25*time.Second)
		defer verifyCancel()
		acct, err := m.engine.AddOAuthAccount(verifyCtx, cfg, res.Secrets)
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 添加 Outlook 账号 %s 失败: %s", cfg.Email, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				m.imapBusy.Set(false)
				m.imapPendingHint.Set("")
				m.imapError.Set(err.Error())
				m.flashActionState(m.imapAddState, ActionError, 2400*time.Millisecond)
			})
			return
		}

		m.reloadFromEngine()
		m.dispatch(func() {
			if !m.isCurrentIMAPOp(seq) {
				return
			}
			prevExp := m.expandedAcct.Peek()
			exp := make(map[string]bool, len(prevExp)+1)
			for k, v := range prevExp {
				exp[k] = v
			}
			exp[acct.ID] = true
			m.expandedAcct.Set(exp)
			m.imapEmail.Set("")
			m.imapPassword.Set("")
			m.imapDisplayName.Set("")
			m.imapBusy.Set(false)
			m.imapPendingHint.Set("")
			m.imapSuccess.Set("已添加 " + acct.Email + "，正在后台同步，可继续添加其他邮箱")
			m.flashActionState(m.imapAddState, ActionSuccess, 1800*time.Millisecond)
			m.Notify("已添加 Outlook 邮箱 " + acct.Email + "，正在后台同步")
		})
		m.beginSyncOp()
		syncCtx, syncCancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer syncCancel()
		_, syncErr := m.engine.SyncAccount(syncCtx, acct.ID, mail.SyncOptions{
			FolderID:   "INBOX",
			MaxResults: 28,
			OnBatch: func(_ []mail.Message) {
				m.reloadFromEngine()
			},
		})
		m.reloadFromEngine()
		m.endSyncOp(syncErr == nil)
		go m.presyncAllAccounts()
	}()
}

// ReauthorizeMicrosoftAccount 为当前编辑中的 Outlook / Microsoft 365 账号发起浏览器重新授权并刷新本地加密令牌。
func (m *MailModel) ReauthorizeMicrosoftAccount() {
	if m.imapBusy.Peek() || m.imapTesting.Peek() || m.engine == nil {
		return
	}
	acctID := strings.TrimSpace(m.manageSelectedID.Peek())
	if acctID == "" {
		m.StartMicrosoftOAuthLogin()
		return
	}
	st := m.engine.Store()
	rawClientID := strings.TrimSpace(m.oauthClientID.Peek())
	rawTenant := strings.TrimSpace(m.oauthTenantID.Peek())
	clientID, resolvedTenant := mail.ResolveMicrosoftClientConfig(st, rawClientID, rawTenant)
	if clientID == "" {
		m.imapError.Set("请先填写 Microsoft Client ID 再重新授权登录")
		m.flashActionState(m.oauthReauthState, ActionError, 2200*time.Millisecond)
		return
	}
	tenant, err := mail.NormalizeMicrosoftTenant(resolvedTenant)
	if err != nil {
		m.imapError.Set(err.Error())
		m.flashActionState(m.oauthReauthState, ActionError, 2200*time.Millisecond)
		return
	}
	if st != nil && rawClientID != "" {
		_ = st.SaveMicrosoftOAuthClient(clientID, rawTenant)
	}

	const authTimeout = 3 * time.Minute
	seq, ctx, cancel := m.beginIMAPOp(authTimeout)
	m.imapBusy.Set(true)
	m.oauthReauthState.Set(ActionPending)
	m.imapError.Set("")
	m.imapSuccess.Set("")
	m.startIMAPCountdown(seq, ctx, "请在浏览器中重新登录并授权微软账号", authTimeout)

	authFn := m.onAuthorizeMicrosoft
	if authFn == nil {
		authFn = mail.AuthorizeMicrosoft
	}
	hintEmail := strings.TrimSpace(m.imapEmail.Peek())

	go func() {
		defer cancel()
		res, err := authFn(ctx, mail.MicrosoftAuthRequest{
			ClientID:  clientID,
			TenantID:  tenant,
			LoginHint: hintEmail,
			OpenBrowser: func(authURL string) error {
				return mygo.Shell.OpenExternal(authURL)
			},
		})
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 重新授权 Outlook 账号 %s 失败: %s", hintEmail, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				m.imapBusy.Set(false)
				m.imapPendingHint.Set("")
				m.imapError.Set(err.Error())
				m.flashActionState(m.oauthReauthState, ActionError, 2400*time.Millisecond)
			})
			return
		}

		m.dispatch(func() {
			if m.isCurrentIMAPOp(seq) {
				m.imapPendingHint.Set("授权成功，正在验证 IMAP 连接…")
			}
		})
		verifyCtx, verifyCancel := context.WithTimeout(ctx, 25*time.Second)
		defer verifyCancel()
		updated, err := m.engine.ReauthorizeOAuthAccount(verifyCtx, acctID, res.Secrets, res.Email)
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 更新 Outlook 账号 %s 令牌失败: %s", hintEmail, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				m.imapBusy.Set(false)
				m.imapPendingHint.Set("")
				m.imapError.Set(err.Error())
				m.flashActionState(m.oauthReauthState, ActionError, 2400*time.Millisecond)
			})
			return
		}
		m.dispatch(func() {
			if !m.isCurrentIMAPOp(seq) {
				return
			}
			m.imapBusy.Set(false)
			m.imapPendingHint.Set("")
			m.oauthStatusText.Set("已通过 Microsoft OAuth2 授权 · 令牌加密存于本地保险箱并自动刷新")
			m.flashTransientMessage(m.imapSuccess, "已完成微软账号重新授权", 3500*time.Millisecond)
			m.flashActionState(m.oauthReauthState, ActionSuccess, 2000*time.Millisecond)
			m.Notify("已重新授权 Outlook 邮箱：" + updated.Email)
		})
	}()
}

// ShowNewMailPopup 在窗口右上角优雅弹出实时新邮件通知卡片（8 秒后自动收敛关闭，零轮询）。
func (m *MailModel) ShowNewMailPopup(ev mail.NewMailEvent) {
	m.showMailPopupWithKind(ev, false)
}

// DismissNewMailPopup 关闭右上角新邮件通知卡片（seq == 0 表示无条件关闭）。
func (m *MailModel) DismissNewMailPopup(seq uint64) {
	m.dispatch(func() {
		cur := m.newMailPopup.Peek()
		if cur == nil {
			return
		}
		if seq == 0 || cur.Seq == seq {
			m.newMailPopup.Set(nil)
		}
	})
}

// OpenNewMailFromPopup 点击右上角新邮件通知卡片，立即跳转打开该邮件阅读。
func (m *MailModel) OpenNewMailFromPopup(msg mail.Message) {
	m.newMailPopup.Set(nil)
	if strings.HasPrefix(msg.ID, "test-notify-") {
		return
	}
	if id := strings.TrimSpace(msg.ID); id != "" {
		m.OpenMessageByID(id)
		return
	}
	m.JumpToContactMessage(msg)
}

// MarkNewMailReadFromPopup 在新邮件通知卡片上直接一键标为已读并收起卡片。
func (m *MailModel) MarkNewMailReadFromPopup(msg mail.Message) {
	m.newMailPopup.Set(nil)
	readTargets := m.markSingleMessageAndCopiesRead(msg.ID)
	if len(readTargets) > 0 {
		m.syncReadTargetsRemote(readTargets)
		return
	}
	// 兜底：若该邮件尚未同步进前端列表信号，仍直接向引擎与远端提交已读状态
	if m.engine != nil && msg.Provider != mail.ProviderDemo && msg.AccountID != "" && msg.RemoteID != "" {
		m.engine.SetReadLocal(msg.AccountID, msg.RemoteID, true)
		m.syncReadTargetsRemote([]mail.Message{msg})
	}
}

// SaveManagedAccount 保存当前选中已有账号的编辑修改（显示名、标签、标识色、默认发件、服务器参数与可选新授权码）。
func (m *MailModel) SaveManagedAccount() {
	if m.imapBusy.Peek() || m.engine == nil {
		return
	}
	acctID := strings.TrimSpace(m.manageSelectedID.Peek())
	if acctID == "" {
		m.SubmitIMAPAccount()
		return
	}
	cfg, ok := m.accountFormConfig()
	if !ok {
		return
	}
	if cfg.Email == "" {
		m.imapError.Set("邮箱地址不能为空")
		return
	}
	newPass := strings.TrimSpace(m.imapPassword.Peek())
	if cfg.Provider == mail.ProviderOutlook {
		newPass = ""
		if st := m.engine.Store(); st != nil {
			if cid := strings.TrimSpace(m.oauthClientID.Peek()); cid != "" {
				_ = st.SaveMicrosoftOAuthClient(cid, strings.TrimSpace(m.oauthTenantID.Peek()))
			}
		}
	}

	const saveTimeout = 22 * time.Second
	seq, ctx, cancel := m.beginIMAPOp(saveTimeout)
	m.imapBusy.Set(true)
	m.imapSaveState.Set(ActionPending)
	m.imapError.Set("")
	m.imapSuccess.Set("")
	m.startIMAPCountdown(seq, ctx, "正在验证并保存账号配置", saveTimeout)

	go func() {
		defer cancel()
		updated, err := m.engine.UpdateAccount(ctx, cfg, newPass)
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 保存账号 %s 配置失败: %s", cfg.Email, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				if !m.isCurrentIMAPOp(seq) {
					return
				}
				m.imapBusy.Set(false)
				m.imapPendingHint.Set("")
				m.imapError.Set(err.Error())
				m.flashActionState(m.imapSaveState, ActionError, 2200*time.Millisecond)
			})
			return
		}
		m.reloadFromEngine()
		m.dispatch(func() {
			if !m.isCurrentIMAPOp(seq) {
				return
			}
			m.imapBusy.Set(false)
			m.imapPendingHint.Set("")
			m.imapPassword.Set("")
			if updated.IsDefault {
				m.composeFromID.Set(updated.ID)
			}
			m.flashTransientMessage(m.imapSuccess, "已保存账号配置", 3200*time.Millisecond)
			m.flashActionState(m.imapSaveState, ActionSuccess, 1800*time.Millisecond)
			m.Notify("已更新邮箱配置：" + updated.Email)
		})
	}()
}

// TestManagedAccount 在编辑状态下使用当前表单参数测试邮箱连通性。
func (m *MailModel) TestManagedAccount() {
	if m.imapTesting.Peek() || m.imapBusy.Peek() || m.engine == nil {
		return
	}
	cfg, ok := m.accountFormConfig()
	if !ok {
		return
	}
	newPass := strings.TrimSpace(m.imapPassword.Peek())

	const testTimeout = 20 * time.Second
	seq, ctx, cancel := m.beginIMAPOp(testTimeout)
	m.imapTesting.Set(true)
	m.imapTestState.Set(ActionPending)
	m.imapError.Set("")
	m.imapSuccess.Set("")
	hint := fmt.Sprintf("正在测试连接 %s:%d", cfg.IMAPHost, cfg.IMAPPort)
	if (cfg.Provider == mail.ProviderIMAP || cfg.Provider == mail.ProviderOutlook) && cfg.SMTPHost != "" {
		hint = "正在测试 IMAP 和 SMTP 连接"
	}
	m.startIMAPCountdown(seq, ctx, hint, testTimeout)

	go func() {
		defer cancel()
		err := m.engine.TestAccountConnection(ctx, cfg, newPass)
		if !m.isCurrentIMAPOp(seq) {
			return
		}
		if err != nil {
			log.Printf("[mail] 测试账号 %s (%s:%d) 连接失败: %s", cfg.Email, cfg.IMAPHost, cfg.IMAPPort, applog.Sanitize(err.Error()))
		}
		m.dispatch(func() {
			if !m.isCurrentIMAPOp(seq) {
				return
			}
			m.imapTesting.Set(false)
			m.imapPendingHint.Set("")
			if err != nil {
				m.imapError.Set(err.Error())
				m.flashActionState(m.imapTestState, ActionError, 2400*time.Millisecond)
				return
			}
			m.flashTransientMessage(m.imapSuccess, "连接测试成功", 3500*time.Millisecond)
			m.flashActionState(m.imapTestState, ActionSuccess, 2000*time.Millisecond)
		})
	}()
}

// ReorderAccount 拖动重排侧边栏邮箱顺序，并持久化保存至 accounts.json（同时同步顶部账号分段顺序）。
func (m *MailModel) ReorderAccount(fromID, toID string) {
	if fromID == "" || toID == "" || fromID == toID {
		return
	}
	cur := m.accounts.Peek()
	fromIdx, toIdx := -1, -1
	for i, a := range cur {
		if a.ID == fromID {
			fromIdx = i
		}
		if a.ID == toID {
			toIdx = i
		}
	}
	if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
		return
	}
	next := make([]mail.AccountConfig, 0, len(cur))
	for i, a := range cur {
		if i != fromIdx {
			next = append(next, a)
		}
	}
	if toIdx > len(next) {
		toIdx = len(next)
	}
	reordered := make([]mail.AccountConfig, 0, len(cur))
	reordered = append(reordered, next[:toIdx]...)
	reordered = append(reordered, cur[fromIdx])
	reordered = append(reordered, next[toIdx:]...)
	m.accounts.Set(reordered)

	if m.engine != nil && !m.isDemoMode.Peek() {
		_ = m.engine.ReorderAccounts(fromID, toID)
	}
}

func (m *MailModel) RemoveAccount(acctID string) {
	if m.engine == nil || acctID == "" {
		return
	}
	if err := m.engine.RemoveAccount(acctID); err != nil {
		m.Notify("移除账号失败：" + err.Error())
		return
	}
	// 清理指向已移除账号的视图过滤器与撰写发件人/草稿引用，防止残留失效目录或串号发信
	if m.activeAccountID.Peek() == acctID {
		m.activeAccountID.Set("")
		if m.activeScope.Peek() == ScopeAccountFolder {
			m.activeScope.Set(ScopeQuick)
			m.activeView.Set(ViewAllInbox)
			m.activeFolderID.Set("")
			m.activeFolderTxt.Set("")
		}
	}
	if m.composeDraftSource != nil && m.composeDraftSource.AccountID == acctID {
		m.composeDraftSource = nil
	}
	m.reloadFromEngine()
	if m.settingsAccountsMode.Peek() == "edit" {
		m.cancelPendingIMAPOp()
		m.settingsAccountsMode.Set("")
	}
	// 更新管理弹窗选中态
	if accts := m.engine.Accounts(); len(accts) > 0 {
		m.SelectManageAccount(accts[0].ID)
	} else {
		m.StartAddAccount(mail.ProviderGmail)
	}
	m.Notify("已移除该邮箱账号")
}

// MarkAllCurrentRead 将当前列表中的所有未读邮件（含聚合组内全部成员及跨目录同 MessageID 副本）
// 一键标记为已读，并按账号聚合批量异步同步到远端服务器。
func (m *MailModel) MarkAllCurrentRead() {
	m.clearUnreadSticky()
	groups := m.filteredGroups.Peek()
	type msgIDKey struct {
		acctID string
		msgID  string
	}
	targetIDs := make(map[string]bool)
	targetMsgIDs := make(map[msgIDKey]bool)
	for _, g := range groups {
		for _, e := range g.Messages {
			if e.Unread {
				targetIDs[e.ID] = true
				if mid := strings.TrimSpace(e.MessageID); mid != "" {
					targetMsgIDs[msgIDKey{acctID: e.AccountID, msgID: mid}] = true
				}
			}
		}
	}
	if len(targetIDs) == 0 {
		m.Notify("当前列表没有未读邮件")
		return
	}

	list := append([]mail.Message(nil), m.messages.Peek()...)
	var targets []mail.Message
	for i := range list {
		if !list[i].Unread {
			continue
		}
		match := targetIDs[list[i].ID]
		if !match {
			if mid := strings.TrimSpace(list[i].MessageID); mid != "" {
				match = targetMsgIDs[msgIDKey{acctID: list[i].AccountID, msgID: mid}]
			}
		}
		if match {
			list[i].Unread = false
			targets = append(targets, list[i])
		}
	}
	if len(targets) == 0 {
		m.Notify("当前列表没有未读邮件")
		return
	}
	m.messages.Set(list)
	m.setReadBatchLocalByAccount(targets, true)
	m.Notify(fmt.Sprintf("已将 %d 封邮件设为已读", len(targets)))
	m.flashListToolbarConfirm("mark-read")
	m.syncReadTargetsRemoteState(targets, true)
}

// OpenReplyCompose 以标准邮件客户端撰写弹窗打开「回复 / 回复全部 / 转发」：
// 自动填充收件人、抄送地址、主题前缀、对应发件账号及标准引用原文，光标聚焦顶部写正文。
func (m *MailModel) OpenReplyCompose(mode, presetBody string) {
	m.beginComposeSession()
	cur := m.selectedMessage.Peek()
	if cur == nil {
		m.OpenCompose("", "", presetBody)
		return
	}

	// 找到当前邮件所属账号邮箱，供「回复全部」排除自己
	ownEmail := ""
	for _, a := range m.accounts.Peek() {
		if a.ID == cur.AccountID {
			ownEmail = strings.ToLower(strings.TrimSpace(a.Email))
			break
		}
	}

	var toList, ccList []string
	prefix := "Re: "
	switch mode {
	case "回复全部":
		if strings.TrimSpace(cur.FromEmail) != "" {
			toList = append(toList, strings.TrimSpace(cur.FromEmail))
		}
		seen := map[string]bool{}
		if ownEmail != "" {
			seen[ownEmail] = true
		}
		for _, addr := range toList {
			seen[strings.ToLower(extractEmailAddr(addr))] = true
		}
		for _, raw := range append(append([]string(nil), cur.To...), cur.Cc...) {
			addr := strings.TrimSpace(raw)
			key := strings.ToLower(extractEmailAddr(addr))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			ccList = append(ccList, addr)
		}
	case "转发":
		prefix = "Fwd: "
	default:
		mode = "回复"
		if strings.TrimSpace(cur.FromEmail) != "" {
			toList = append(toList, strings.TrimSpace(cur.FromEmail))
		}
	}

	subject := strings.TrimSpace(cur.Subject)
	if !strings.HasPrefix(strings.ToLower(subject), strings.ToLower(strings.TrimSpace(prefix))) {
		subject = prefix + subject
	}

	_, _, timeCN := mail.FormatMessageTimes(cur.Date)
	var rawHTML string
	if cur.HasHTML() {
		rawHTML = strings.TrimSpace(m.ResolveMessageHTMLForRender(*cur))
	}
	rawBody := strings.TrimSpace(m.ResolveMessageText(*cur))
	if rawBody == "" && rawHTML != "" {
		rawBody = mail.HTMLToPlainText(rawHTML)
	}
	if runes := []rune(rawBody); len(runes) > 1600 {
		rawBody = string(runes[:1600]) + "\n…"
	}

	var quoteHeader, quoteMeta, quoteBody string
	if mode == "转发" {
		quoteHeader = "---------- 转发的邮件 ----------"
		var metaBuf strings.Builder
		fmt.Fprintf(&metaBuf, "发件人：%s <%s>\n", cur.FromName, cur.FromEmail)
		fmt.Fprintf(&metaBuf, "时间：%s\n", timeCN)
		fmt.Fprintf(&metaBuf, "主题：%s", cur.Subject)
		if len(cur.To) > 0 {
			fmt.Fprintf(&metaBuf, "\n收件人：%s", strings.Join(cur.To, ", "))
		}
		quoteMeta = metaBuf.String()
		if rawBody != "" {
			quoteBody = quoteMeta + "\n\n" + rawBody
		} else {
			quoteBody = quoteMeta
		}
	} else {
		quoteHeader = fmt.Sprintf("在 %s，%s <%s> 写道：", timeCN, cur.FromName, cur.FromEmail)
		quoteBody = rawBody
	}

	m.confirmSendPending.Set(false)
	m.composeTitle.Set(mode)
	fromID := m.resolveComposeFromID(cur.AccountID)
	m.composeFromID.Set(fromID)
	m.composeTo.Set(strings.Join(toList, ", "))
	m.composeCc.Set(strings.Join(ccList, ", "))
	m.composeCcExpanded.Set(len(ccList) > 0)
	m.CloseComposeContactPicker()
	m.composeSubject.Set(subject)
	sigText, sigOn := m.resolveDefaultAccountSignature(fromID)
	m.composeSigEnabled.Set(sigOn)
	m.composeSigText.Set(sigText)
	m.composeBody.Set(presetBody)
	m.composeBodyHTML.Set("")
	m.composeMentionContext.Set("")
	m.composeEditorSeq.Set(m.composeEditorSeq.Peek() + 1)
	m.composeQuotedHeader.Set(quoteHeader)
	m.composeQuotedMeta.Set(quoteMeta)
	m.composeQuotedBody.Set(quoteBody)
	m.composeQuotedHTML.Set(rawHTML)
	includeQuote := m.includeQuoteOnReply.Peek()
	if mode == "转发" {
		includeQuote = true
	}
	m.composeIncludeQuote.Set(includeQuote)
	if mode != "转发" {
		m.composeInReplyTo.Set(cur.MessageID)
		m.composeReferences.Set(cur.MessageID)
		m.composeThreadID.Set(cur.ThreadID)
	} else {
		m.composeInReplyTo.Set("")
		m.composeReferences.Set("")
		m.composeThreadID.Set("")
	}
	m.composeAttachments.Set(nil)
	m.composeDraftState.Set(ActionIdle)
	m.composeFromMenuOpen.Set(false)
	m.composeOpen.Set(true)
}

// PickComposeAttachments 打开系统原生文件选择器，为当前撰写/回复邮件添加本地附件。
func (m *MailModel) PickComposeAttachments() {
	opSessionID := m.composeSessionID
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   m.win,
			Title:    "选择要添加的附件",
			Multiple: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		var added []mail.OutgoingAttachment
		for _, p := range paths {
			info, serr := os.Stat(p)
			if serr != nil || info.IsDir() {
				continue
			}
			added = append(added, mail.OutgoingAttachment{
				Path:     p,
				Filename: filepath.Base(p),
				Size:     info.Size(),
			})
		}
		if len(added) == 0 {
			return
		}
		m.dispatch(func() {
			if m.composeSessionID != opSessionID || !m.composeOpen.Peek() {
				return
			}
			cur := append([]mail.OutgoingAttachment(nil), m.composeAttachments.Peek()...)
			seen := map[string]bool{}
			for _, a := range cur {
				seen[a.Path] = true
			}
			for _, a := range added {
				if !seen[a.Path] {
					cur = append(cur, a)
					seen[a.Path] = true
				}
			}
			m.composeAttachments.Set(cur)
		})
	}()
}

// CloseCompose 统一关闭撰写/回复弹窗并递增会话代际，立即作废未返回的快照、文件选择与草稿附件下载回调。
func (m *MailModel) CloseCompose() {
	m.onComposeClosed()
	m.confirmSendPending.Set(false)
	m.composeFromMenuOpen.Set(false)
	m.CloseComposeContactPicker()
	m.composeOpen.Set(false)
}

// onComposeClosed 供弹窗被任意方式关闭（含点击遮罩/Esc）时递增会话代际并取消在途草稿附件下载（不写 Signal）。
func (m *MailModel) onComposeClosed() {
	m.composeSessionID++
	m.composeClosing = false
	m.cancelDraftAttachmentRetry()
}

// RemoveComposeAttachment 从当前撰写/回复邮件中移除指定本地附件。
func (m *MailModel) RemoveComposeAttachment(path string) {
	cur := m.composeAttachments.Peek()
	out := make([]mail.OutgoingAttachment, 0, len(cur))
	for _, a := range cur {
		if a.Path != path {
			out = append(out, a)
		}
	}
	m.composeAttachments.Set(out)
}

// InsertComposeFormat 向撰写正文末尾追加快捷格式片段（供纯文本降级模式与单测使用）。
func (m *MailModel) InsertComposeFormat(snippet string) {
	cur := m.composeBody.Peek()
	if cur != "" && !strings.HasSuffix(cur, "\n") && strings.HasPrefix(snippet, "\n") {
		m.composeBody.Set(cur + snippet)
		return
	}
	if cur != "" && !strings.HasSuffix(cur, "\n") && !strings.HasSuffix(cur, " ") && !strings.HasPrefix(snippet, "\n") {
		m.composeBody.Set(cur + " " + snippet)
		return
	}
	m.composeBody.Set(cur + strings.TrimPrefix(snippet, "\n"))
}

// ExecComposeFormat 优先向原生富文本编辑器下发所见即所得排版命令；
// 若当前处于纯文本降级模式（如无 WebView 环境），自动回退插入对应 Markdown 语法片段。
func (m *MailModel) ExecComposeFormat(cmd, fallbackSnippet string) {
	if m.onExecComposeEditorCmd != nil && (m.composeEditorCapable || m.composeEditorView.Peek() != nil) {
		val := ""
		if cmd == "link" {
			clip := strings.TrimSpace(mygo.Clipboard.ReadText())
			low := strings.ToLower(clip)
			if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "mailto:") {
				val = clip
			}
		}
		m.onExecComposeEditorCmd(cmd, val)
		return
	}
	if fallbackSnippet != "" {
		m.InsertComposeFormat(fallbackSnippet)
	}
}

// ToggleComposeSignatureInline 在当前撰写窗口切换本封邮件的签名开关（不改动该邮箱的全局默认配置）；
// 若当前发件邮箱尚未配置签名，点击直接跳转「设置 → 撰写与签名」并选中该邮箱。
func (m *MailModel) ToggleComposeSignatureInline() {
	fromID := m.resolveComposeFromID(m.composeFromID.Peek())
	cfg, ok := m.AccountSignatureFor(fromID)
	if !ok {
		m.CloseCompose()
		m.OpenSignatureSettings(fromID)
		return
	}
	next := !m.composeSigEnabled.Peek()
	m.composeSigEnabled.Set(next)
	if next {
		m.composeSigText.Set(strings.TrimSpace(cfg.Text))
	} else {
		m.composeSigText.Set("")
	}
}

func extractEmailAddr(raw string) string {
	s := strings.TrimSpace(raw)
	if lt := strings.LastIndexByte(s, '<'); lt >= 0 {
		if gt := strings.IndexByte(s[lt+1:], '>'); gt > 0 {
			return strings.TrimSpace(s[lt+1 : lt+1+gt])
		}
	}
	return s
}

func extractDisplayName(raw string) string {
	s := strings.TrimSpace(raw)
	if lt := strings.LastIndexByte(s, '<'); lt > 0 {
		name := strings.Trim(strings.TrimSpace(s[:lt]), `"' `)
		if name != "" {
			return name
		}
	}
	return ""
}

// OpenContactHistory 点击任意发件人 / 收件人 / 抄送人，打开与该联系人的往来邮件记录弹窗。
func (m *MailModel) OpenContactHistory(name, rawAddr string) {
	displayName, email := m.ResolveContactDisplayPeek(name, rawAddr)
	if email == "" {
		return
	}
	if displayName == "" {
		displayName = email
	}
	m.ResetContactDialogSelection()
	m.contactDialogName.Set(displayName)
	m.contactDialogEmail.Set(email)
	m.contactDialogSearch.Set("")
	m.contactDialogOpen.Set(true)
}

// CloseContactHistoryDialog 关闭「往来邮件」弹窗并重置多选及二次确认状态。
func (m *MailModel) CloseContactHistoryDialog() {
	m.ResetContactDialogSelection()
	m.contactDialogOpen.Set(false)
}

// ResetContactDialogSelection 退出「往来邮件」弹窗的多选模式并清空已勾选集合与彻底删除确认态。
func (m *MailModel) ResetContactDialogSelection() {
	if m.contactDialogMultiSelect.Peek() {
		m.contactDialogMultiSelect.Set(false)
	}
	if len(m.contactDialogSelectedIDs.Peek()) > 0 {
		m.contactDialogSelectedIDs.Set(map[string]bool{})
	}
	if m.contactDialogAnchorID.Peek() != "" {
		m.contactDialogAnchorID.Set("")
	}
	if m.contactDialogConfirmPerm.Peek() {
		m.contactDialogConfirmPerm.Set(false)
	}
}

// ToggleContactDialogMultiSelect 切换「往来邮件」弹窗的多选状态。
func (m *MailModel) ToggleContactDialogMultiSelect() {
	if m.contactDialogMultiSelect.Peek() || len(m.contactDialogSelectedIDs.Peek()) > 0 {
		m.ResetContactDialogSelection()
		return
	}
	m.contactDialogConfirmPerm.Set(false)
	m.contactDialogMultiSelect.Set(true)
}

// ToggleContactDialogMessage 在「往来邮件」弹窗中切换单封邮件的勾选状态。
func (m *MailModel) ToggleContactDialogMessage(id string) {
	if id == "" {
		return
	}
	if !m.contactDialogMultiSelect.Peek() {
		m.contactDialogMultiSelect.Set(true)
	}
	cur := m.contactDialogSelectedIDs.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		if v {
			next[k] = true
		}
	}
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	m.contactDialogAnchorID.Set(id)
	m.contactDialogConfirmPerm.Set(false)
	m.contactDialogSelectedIDs.Set(next)
}

// SelectContactDialogRange 在「往来邮件」弹窗中按 Shift 区间连选从锚点到 targetID 的邮件。
func (m *MailModel) SelectContactDialogRange(visible []mail.Message, targetID string, additive bool) {
	if targetID == "" || len(visible) == 0 {
		return
	}
	targetIdx := -1
	anchorID := m.contactDialogAnchorID.Peek()
	anchorIdx := -1
	for i, item := range visible {
		if item.ID == targetID {
			targetIdx = i
		}
		if anchorID != "" && item.ID == anchorID {
			anchorIdx = i
		}
	}
	if targetIdx < 0 {
		return
	}
	if anchorIdx < 0 {
		m.ToggleContactDialogMessage(targetID)
		return
	}
	if !m.contactDialogMultiSelect.Peek() {
		m.contactDialogMultiSelect.Set(true)
	}
	lo, hi := anchorIdx, targetIdx
	if lo > hi {
		lo, hi = hi, lo
	}
	next := make(map[string]bool, hi-lo+1)
	if additive {
		for k, v := range m.contactDialogSelectedIDs.Peek() {
			if v {
				next[k] = true
			}
		}
	}
	for i := lo; i <= hi; i++ {
		next[visible[i].ID] = true
	}
	m.contactDialogConfirmPerm.Set(false)
	m.contactDialogSelectedIDs.Set(next)
}

// ToggleContactDialogSelectAll 在「往来邮件」弹窗中全选或取消全选当前可见列表。
func (m *MailModel) ToggleContactDialogSelectAll(visible []mail.Message) {
	if len(visible) == 0 {
		return
	}
	if !m.contactDialogMultiSelect.Peek() {
		m.contactDialogMultiSelect.Set(true)
	}
	sel := m.contactDialogSelectedIDs.Peek()
	allSelected := true
	for _, item := range visible {
		if !sel[item.ID] {
			allSelected = false
			break
		}
	}
	m.contactDialogConfirmPerm.Set(false)
	if allSelected {
		m.contactDialogSelectedIDs.Set(map[string]bool{})
		return
	}
	next := make(map[string]bool, len(visible))
	for _, item := range visible {
		next[item.ID] = true
	}
	m.contactDialogSelectedIDs.Set(next)
}

// ContactDialogSelectedMessages 按当前展示顺序返回「往来邮件」弹窗中已勾选的可见邮件。
func (m *MailModel) ContactDialogSelectedMessages(visible []mail.Message) []mail.Message {
	sel := m.contactDialogSelectedIDs.Peek()
	if len(sel) == 0 || len(visible) == 0 {
		return nil
	}
	out := make([]mail.Message, 0, len(sel))
	for _, item := range visible {
		if sel[item.ID] {
			out = append(out, item)
		}
	}
	return out
}

// TrashSelectedContactDialogMessages 将「往来邮件」弹窗中勾选的邮件批量移至废纸篓。
func (m *MailModel) TrashSelectedContactDialogMessages(visible []mail.Message) {
	targets := m.ContactDialogSelectedMessages(visible)
	if len(targets) == 0 {
		return
	}
	m.contactDialogConfirmPerm.Set(false)
	m.contactDialogSelectedIDs.Set(map[string]bool{})
	m.contactDialogAnchorID.Set("")
	m.deleteMessageListInternal(targets, false)
}

// PermanentDeleteSelectedContactDialogMessages 将「往来邮件」弹窗中勾选的邮件批量彻底永久删除。
func (m *MailModel) PermanentDeleteSelectedContactDialogMessages(visible []mail.Message) {
	targets := m.ContactDialogSelectedMessages(visible)
	if len(targets) == 0 {
		return
	}
	m.contactDialogConfirmPerm.Set(false)
	m.contactDialogSelectedIDs.Set(map[string]bool{})
	m.contactDialogAnchorID.Set("")
	m.permanentDeleteMessageListInternal(targets, false)
}

// ResolveContactDisplay 响应式解析联系人的最佳显示名称（手动通讯录姓名最高优先，其次历史往来中文名）与纯邮箱地址。
func (m *MailModel) ResolveContactDisplay(rawName, rawAddr string) (displayName, email string) {
	email = strings.TrimSpace(extractEmailAddr(rawAddr))
	if manualName := m.manualContactNameFor(strings.ToLower(email), true); manualName != "" {
		return manualName, email
	}
	var nameIdx map[string]string
	if m.contactNameMap != nil {
		nameIdx = m.contactNameMap.Get()
	}
	return resolveContactWithIndex(nameIdx, rawName, rawAddr)
}

// ResolveContactDisplayPeek 非响应式读取联系人最佳显示名称与纯邮箱地址（用于点击回调与静态 Tooltip）。
func (m *MailModel) ResolveContactDisplayPeek(rawName, rawAddr string) (displayName, email string) {
	email = strings.TrimSpace(extractEmailAddr(rawAddr))
	if manualName := m.manualContactNameFor(strings.ToLower(email), false); manualName != "" {
		return manualName, email
	}
	var nameIdx map[string]string
	if m.contactNameMap != nil {
		nameIdx = m.contactNameMap.Peek()
	}
	return resolveContactWithIndex(nameIdx, rawName, rawAddr)
}

func resolveContactWithIndex(nameIdx map[string]string, rawName, rawAddr string) (displayName, email string) {
	email = strings.TrimSpace(extractEmailAddr(rawAddr))
	key := strings.ToLower(email)

	localName := strings.Trim(strings.TrimSpace(rawName), `"' `)
	if localName == "" {
		localName = extractDisplayName(rawAddr)
	}
	best := localName
	if key != "" && nameIdx != nil {
		if known := strings.TrimSpace(nameIdx[key]); known != "" {
			if contactNameRank(known, key) > contactNameRank(best, key) {
				best = known
			}
		}
	}
	if best == "" || strings.EqualFold(best, email) {
		if at := strings.IndexByte(email, '@'); at > 0 {
			best = email[:at]
		} else {
			best = email
		}
	}
	if best == "" {
		best = "未知发件人"
	}
	return best, email
}

// contactNameRank 评估联系人姓名质量：中文名(3) > 真实英文/组织名(2) > 邮箱前缀(1) > 空或纯邮箱(0)。
func contactNameRank(name, emailLower string) int {
	n := strings.Trim(strings.TrimSpace(name), `"' `)
	if n == "" {
		return 0
	}
	nl := strings.ToLower(n)
	if emailLower != "" && nl == emailLower {
		return 0
	}
	for _, r := range n {
		if unicode.Is(unicode.Han, r) {
			return 3
		}
	}
	if emailLower != "" {
		if at := strings.IndexByte(emailLower, '@'); at > 0 && nl == emailLower[:at] {
			return 1
		}
	}
	return 2
}

// contactAvatarInitial 提取联系人显示名称的首字符作为圆形磨砂头像文字。
func contactAvatarInitial(displayName, fallback string) string {
	for _, r := range strings.TrimSpace(displayName) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			return strings.ToUpper(string(r))
		}
	}
	if fallback != "" {
		return fallback
	}
	return "?"
}

// AccountBadgeFor 响应式返回指定账号最新的侧栏标签与标识色，保证编辑账号标签后列表实时更新。
func (m *MailModel) AccountBadgeFor(accountID, fallbackLabel, fallbackColor string) (label, colorHex string) {
	for _, a := range m.accounts.Get() {
		if a.ID == accountID {
			lbl := accountSidebarTitle(a)
			col := a.ColorHex
			if col == "" {
				col = fallbackColor
			}
			return lbl, col
		}
	}
	return fallbackLabel, fallbackColor
}

// MessagesWithContact 返回与指定邮箱地址有关的全部历史往来邮件（含发件人、收件人、抄送人命中，去重倒序）。
func (m *MailModel) MessagesWithContact(email string) []mail.Message {
	target := strings.ToLower(strings.TrimSpace(extractEmailAddr(email)))
	if target == "" {
		return nil
	}
	selfEmails := make(map[string]bool)
	for _, a := range m.accounts.Get() {
		if addr := strings.ToLower(strings.TrimSpace(a.Email)); addr != "" {
			selfEmails[addr] = true
		}
	}
	seen := map[string]bool{}
	var out []mail.Message
	for _, msg := range m.messages.Get() {
		if msg.Deleted {
			continue
		}
		fromAddr := strings.ToLower(strings.TrimSpace(extractEmailAddr(msg.FromEmail)))
		// 1. 对方直接发来的邮件
		matched := fromAddr == target
		// 2. 我方发出且收件人或抄送包含对方的邮件（过滤掉第三方群发给多人的无关通知）
		if !matched && (msg.FolderRole == mail.RoleSent || selfEmails[fromAddr]) {
			for _, addr := range msg.To {
				if strings.EqualFold(extractEmailAddr(addr), target) {
					matched = true
					break
				}
			}
			if !matched {
				for _, addr := range msg.Cc {
					if strings.EqualFold(extractEmailAddr(addr), target) {
						matched = true
						break
					}
				}
			}
		}
		if matched && markUniqueMsg(seen, msg) {
			out = append(out, msg)
		}
	}
	return out
}

// resetOverlaysAndFiltersForJump 在通知或跨视图跳转前统一收起遮挡弹窗并清空搜索与筛选条件。
func (m *MailModel) resetOverlaysAndFiltersForJump() {
	m.CloseSettings()
	m.CloseManageAccounts()
	m.CloseContactsDialog()
	m.CloseContactHistoryDialog()
	m.sortMenuOpen.Set(false)
	m.filterMenuOpen.Set(false)
	if m.palette != nil {
		m.palette.Open.Set(false)
	}

	// 清空可能隐藏目标邮件的搜索关键词与过滤条件
	m.clearUnreadSticky()
	if m.searchQuery.Peek() != "" {
		m.searchQuery.Set("")
	}
	if m.searchField.Peek() != mail.SearchFieldAll {
		m.searchField.Set(mail.SearchFieldAll)
	}
	if m.localSearchField.Peek() != mail.SearchFieldAll {
		m.localSearchField.Set(mail.SearchFieldAll)
	}
	if m.remoteSearchQuery.Peek() != "" {
		m.remoteSearchQuery.Set("")
	}
	if m.remoteSearchField.Peek() != mail.SearchFieldAll {
		m.remoteSearchField.Set(mail.SearchFieldAll)
	}
	if len(m.remoteSearchHits.Peek()) > 0 {
		m.remoteSearchHits.Set(map[string]bool{})
	}
	if m.filterOnlyUnread.Peek() {
		m.filterOnlyUnread.Set(false)
	}
	if m.filterOnlyAttach.Peek() {
		m.filterOnlyAttach.Set(false)
	}
	if m.filterOnlyStar.Peek() {
		m.filterOnlyStar.Set(false)
	}
}

// JumpToContactMessage 从系统通知、通知卡片、托盘或「往来邮件」弹窗点击某封邮件，
// 自动复位遮挡弹窗与筛选条件、切至对应视图并滚动左列表高亮选中该邮件。
func (m *MailModel) JumpToContactMessage(msg mail.Message) {
	// 优先读取本地最新快照，避免点击历史通知时沿用过期目录/归档/删除状态
	if id := strings.TrimSpace(msg.ID); id != "" {
		msgs := m.messages.Peek()
		if idx, ok := m.messageIdxByID.Peek()[id]; ok && idx >= 0 && idx < len(msgs) {
			msg = msgs[idx]
		}
	}

	m.resetOverlaysAndFiltersForJump()

	switch {
	case msg.Deleted || msg.FolderRole == mail.RoleTrash:
		m.activeScope.Set(ScopeQuick)
		m.activeView.Set(ViewTrash)
		m.activeAccountID.Set("")
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	case msg.FolderRole == mail.RoleSent:
		m.activeScope.Set(ScopeQuick)
		m.activeView.Set(ViewSent)
		m.activeAccountID.Set("")
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	case msg.FolderRole == mail.RoleDrafts:
		m.activeScope.Set(ScopeQuick)
		m.activeView.Set(ViewDrafts)
		m.activeAccountID.Set("")
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	case msg.Archived || msg.FolderRole == mail.RoleArchive:
		m.activeScope.Set(ScopeQuick)
		m.activeView.Set(ViewArchive)
		m.activeAccountID.Set("")
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	case matchQuickView(msg, ViewAllInbox):
		m.activeScope.Set(ScopeQuick)
		m.activeView.Set(ViewAllInbox)
		m.activeAccountID.Set("")
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	case msg.AccountID != "" && len(msg.FolderIDs) > 0 && strings.TrimSpace(msg.FolderIDs[0]) != "":
		folderID := strings.TrimSpace(msg.FolderIDs[0])
		folderName := folderID
		for _, f := range m.foldersByAcct.Peek()[msg.AccountID] {
			if f.ID == folderID {
				if strings.TrimSpace(f.Name) != "" {
					folderName = f.Name
				}
				break
			}
		}
		m.activeScope.Set(ScopeAccountFolder)
		m.activeAccountID.Set(msg.AccountID)
		m.activeFolderID.Set(folderID)
		m.activeFolderTxt.Set(folderName)
		oldExp := m.expandedAcct.Peek()
		if !oldExp[msg.AccountID] {
			nextExp := make(map[string]bool, len(oldExp)+1)
			for k, v := range oldExp {
				nextExp[k] = v
			}
			nextExp[msg.AccountID] = true
			m.expandedAcct.Set(nextExp)
		}
	default:
		m.activeScope.Set(ScopeQuick)
		m.activeView.Set(ViewAllInbox)
		m.activeAccountID.Set("")
		m.activeFolderID.Set("")
		m.activeFolderTxt.Set("")
	}

	m.syncCurrentFolderPageState()
	m.SelectMessage(msg.ID)
	m.scrollListToMessage(m.selectedID.Peek(), listScrollModeCenter)
}

// SuggestRecipientContacts 根据收件人/抄送栏最后一个逗号后的输入片段（支持 @ 前缀）实时推荐最多 6 位联系人。
func (m *MailModel) SuggestRecipientContacts(rawInput string) []ContactEntry {
	token := lastCommaToken(rawInput)
	token = strings.TrimPrefix(token, "@")
	q := strings.ToLower(strings.TrimSpace(token))
	if q == "" {
		return nil
	}
	existing := map[string]bool{}
	for _, prev := range splitRecipients(rawInput) {
		addr := strings.ToLower(extractEmailAddr(prev))
		if addr != "" && addr != q {
			existing[addr] = true
		}
	}
	var out []ContactEntry
	for _, c := range m.knownContacts.Get() {
		// 若当前输入已经精确等于完整邮箱地址，不再弹出多余的自身补全项
		if strings.EqualFold(c.Email, q) {
			return nil
		}
		if existing[strings.ToLower(c.Email)] {
			continue
		}
		if strings.Contains(strings.ToLower(c.Name), q) || strings.Contains(strings.ToLower(c.Email), q) || strings.Contains(strings.ToLower(c.Group), q) {
			out = append(out, c)
			if len(out) >= 6 {
				break
			}
		}
	}
	return out
}

// ApplyRecipientSuggestion 将选中的联系人补全到收件人或抄送输入框，并自动追加分隔逗号。
func (m *MailModel) ApplyRecipientSuggestion(sig *myui.Signal[string], c ContactEntry) {
	raw := sig.Peek()
	idx := strings.LastIndexAny(raw, ",，;")
	prefix := ""
	if idx >= 0 {
		prefix = strings.TrimSpace(raw[:idx+1])
		if prefix != "" {
			prefix += " "
		}
	}
	sig.Set(prefix + c.Email + ", ")
}

// SuggestBodyMentionContacts 监听正文中正在输入的 `@联系人` 片段，实时返回匹配的联系人建议列表。
func (m *MailModel) SuggestBodyMentionContacts(body string) []ContactEntry {
	q, ok := trailingAtMentionQuery(body)
	if !ok {
		return nil
	}
	qLower := strings.ToLower(q)
	var out []ContactEntry
	for _, c := range m.knownContacts.Get() {
		if qLower == "" || strings.Contains(strings.ToLower(c.Name), qLower) || strings.Contains(strings.ToLower(c.Email), qLower) || strings.Contains(strings.ToLower(c.Group), qLower) {
			out = append(out, c)
			if len(out) >= 6 {
				break
			}
		}
	}
	return out
}

// ApplyBodyMention 将正文中光标前（或末尾）的 `@关键词` 替换为标准联系人称呼，并在需要时自动同步加入收件人/抄送。
func (m *MailModel) ApplyBodyMention(c ContactEntry) {
	mention := "@" + c.Name
	if c.Name == "" {
		mention = "@" + c.Email
	}
	if m.onApplyComposeEditorMention != nil && (m.composeEditorCapable || m.composeEditorView.Peek() != nil) {
		m.composeMentionContext.Set("")
		m.onApplyComposeEditorMention(mention)
	} else {
		body := m.composeBody.Peek()
		atIdx := strings.LastIndexByte(body, '@')
		if atIdx < 0 {
			return
		}
		m.composeBody.Set(body[:atIdx] + mention + " ")
	}
	// 若收件人为空，顺手补入收件人；否则若不在收件人/抄送中，自动补入抄送方便触达
	toRaw := strings.TrimSpace(m.composeTo.Peek())
	ccRaw := strings.TrimSpace(m.composeCc.Peek())
	allRaw := strings.ToLower(toRaw + " " + ccRaw)
	if !strings.Contains(allRaw, strings.ToLower(c.Email)) {
		if toRaw == "" {
			m.composeTo.Set(c.Email)
		} else if ccRaw == "" {
			m.composeCc.Set(c.Email)
			m.composeCcExpanded.Set(true)
		} else {
			m.composeCc.Set(ccRaw + ", " + c.Email)
			m.composeCcExpanded.Set(true)
		}
	}
}

// ToggleComposeCcExpanded 在写信弹窗中展开或收起抄送栏（已填抄送人时保持展开，避免误隐内容）。
func (m *MailModel) ToggleComposeCcExpanded() {
	if !m.composeCcExpanded.Peek() {
		m.composeCcExpanded.Set(true)
		return
	}
	if strings.TrimSpace(m.composeCc.Peek()) == "" {
		m.composeCcExpanded.Set(false)
	}
}

// OpenComposeContactPicker 从写信收件人/抄送栏打开已保存联系人多选弹窗。
func (m *MailModel) OpenComposeContactPicker(target string) {
	if target != "cc" {
		target = "to"
	}
	if target == "cc" {
		m.composeCcExpanded.Set(true)
	}
	m.composeFromMenuOpen.Set(false)
	if !m.isDemoMode.Peek() && m.engine != nil {
		m.refreshContactsFromEngine()
	}
	m.composeContactPickerTarget.Set(target)
	m.composeContactPickerQuery.Set("")
	m.composeContactPickerSelected.Set(map[string]bool{})
	m.composeContactPickerOpen.Set(true)
}

// CloseComposeContactPicker 关闭写信联系人多选弹窗并清理临时搜索与勾选状态。
func (m *MailModel) CloseComposeContactPicker() {
	m.composeContactPickerOpen.Set(false)
	m.composeContactPickerQuery.Set("")
	m.composeContactPickerSelected.Set(map[string]bool{})
}

// ToggleComposeContactPickerEmail 在写信联系人多选弹窗中切换某位联系人的选中状态。
func (m *MailModel) ToggleComposeContactPickerEmail(email string) {
	key := strings.ToLower(strings.TrimSpace(extractEmailAddr(email)))
	if key == "" {
		return
	}
	cur := m.composeContactPickerSelected.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		if v {
			next[k] = true
		}
	}
	if next[key] {
		delete(next, key)
	} else {
		next[key] = true
	}
	m.composeContactPickerSelected.Set(next)
}

// ComposeContactPickerCandidates 返回写信联系人选择弹窗中按搜索关键字过滤后的已保存联系人列表。
func (m *MailModel) ComposeContactPickerCandidates() []ContactEntry {
	query := strings.TrimSpace(m.composeContactPickerQuery.Get())
	qLow := strings.ToLower(query)

	var entries []ContactEntry
	if m.contacts != nil {
		book := m.contacts.book.Get()
		if len(book) > 0 {
			sorted := append([]mail.Contact(nil), book...)
			mail.SortContacts(sorted)
			entries = make([]ContactEntry, 0, len(sorted))
			for _, c := range sorted {
				if qLow != "" && !mail.MatchContactFilter(c, mail.ContactFilter{Query: query}) {
					continue
				}
				name := strings.TrimSpace(c.DisplayName)
				if name == "" {
					name = c.Email
				}
				entries = append(entries, ContactEntry{
					Email:   c.Email,
					Name:    name,
					Group:   c.GroupName,
					Starred: c.Starred,
					Count:   c.InteractionCount,
				})
			}
			return entries
		}
	}

	known := m.knownContacts.Get()
	entries = make([]ContactEntry, 0, len(known))
	for _, c := range known {
		if qLow != "" &&
			!strings.Contains(strings.ToLower(c.Name), qLow) &&
			!strings.Contains(strings.ToLower(c.Email), qLow) &&
			!strings.Contains(strings.ToLower(c.Group), qLow) {
			continue
		}
		entries = append(entries, c)
	}
	return entries
}

// ComposeContactPickerExistingSet 返回当前目标字段（收件人或抄送）中已包含的邮箱集合（小写）。
func (m *MailModel) ComposeContactPickerExistingSet() map[string]bool {
	target := m.composeContactPickerTarget.Get()
	raw := m.composeTo.Get()
	if target == "cc" {
		raw = m.composeCc.Get()
	}
	existing := map[string]bool{}
	for _, item := range splitRecipients(raw) {
		addr := strings.ToLower(strings.TrimSpace(extractEmailAddr(item)))
		if addr != "" {
			existing[addr] = true
		}
	}
	return existing
}

// ConfirmComposeContactPicker 将联系人选择弹窗中勾选的联系人去重合并至目标输入框并关闭弹窗。
func (m *MailModel) ConfirmComposeContactPicker() {
	selected := m.composeContactPickerSelected.Peek()
	if len(selected) == 0 {
		m.CloseComposeContactPicker()
		return
	}
	target := m.composeContactPickerTarget.Peek()
	sig := m.composeTo
	if target == "cc" {
		sig = m.composeCc
	}

	parts := splitRecipients(sig.Peek())
	seen := make(map[string]bool, len(parts)+len(selected))
	for _, p := range parts {
		if addr := strings.ToLower(strings.TrimSpace(extractEmailAddr(p))); addr != "" {
			seen[addr] = true
		}
	}

	// 按通讯录顺序追加，确保展示顺序与写入顺序一致
	added := map[string]bool{}
	if m.contacts != nil {
		sorted := append([]mail.Contact(nil), m.contacts.book.Peek()...)
		mail.SortContacts(sorted)
		for _, c := range sorted {
			key := strings.ToLower(strings.TrimSpace(extractEmailAddr(c.Email)))
			if key == "" || !selected[key] || seen[key] {
				continue
			}
			parts = append(parts, strings.TrimSpace(c.Email))
			seen[key] = true
			added[key] = true
		}
	}
	for _, c := range m.knownContacts.Peek() {
		key := strings.ToLower(strings.TrimSpace(extractEmailAddr(c.Email)))
		if key == "" || !selected[key] || seen[key] || added[key] {
			continue
		}
		parts = append(parts, strings.TrimSpace(c.Email))
		seen[key] = true
		added[key] = true
	}
	for key, ok := range selected {
		if !ok || seen[key] {
			continue
		}
		parts = append(parts, key)
		seen[key] = true
	}

	sig.Set(strings.Join(parts, ", "))
	if target == "cc" && len(parts) > 0 {
		m.composeCcExpanded.Set(true)
	}
	m.CloseComposeContactPicker()
}

func lastCommaToken(raw string) string {
	idx := strings.LastIndexAny(raw, ",，;")
	if idx < 0 {
		return strings.TrimSpace(raw)
	}
	return strings.TrimSpace(raw[idx+1:])
}

func trailingAtMentionQuery(body string) (string, bool) {
	atIdx := strings.LastIndexByte(body, '@')
	if atIdx < 0 {
		return "", false
	}
	// `@` 必须位于开头或空白/标点之后，避免把正常邮箱地址中间的 `@` 误判为提及
	if atIdx > 0 {
		prev := body[atIdx-1]
		if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '_' || prev == '-' {
			return "", false
		}
	}
	tail := body[atIdx+1:]
	if strings.ContainsAny(tail, " \t\r\n") || len([]rune(tail)) > 24 {
		return "", false
	}
	return tail, true
}

func hasAccountID(accts []mail.AccountConfig, id string) bool {
	for _, a := range accts {
		if a.ID == id {
			return true
		}
	}
	return false
}

func (m *MailModel) resolveComposeFromID(preferred string) string {
	accts := m.accounts.Peek()
	if len(accts) == 0 {
		return ""
	}
	if p := strings.TrimSpace(preferred); p != "" && hasAccountID(accts, p) {
		return p
	}
	if active := strings.TrimSpace(m.activeAccountID.Peek()); active != "" && hasAccountID(accts, active) {
		return active
	}
	if cur := strings.TrimSpace(m.composeFromID.Peek()); cur != "" && hasAccountID(accts, cur) {
		return cur
	}
	return accts[0].ID
}

const plainSignatureDivider = "──────────"

func appendSignatureBlock(body, sigText string) string {
	sig := strings.TrimSpace(sigText)
	if sig == "" {
		return body
	}
	block := plainSignatureDivider + "\n" + sig
	if strings.Contains(body, block) || strings.Contains(body, "--\n"+sig) || strings.Contains(body, "-- \n"+sig) {
		return body
	}
	if strings.TrimSpace(body) == "" {
		return block
	}
	return strings.TrimRight(body, "\n") + "\n\n" + block
}

func stripSignatureBlock(body, sigText string) string {
	sig := strings.TrimSpace(sigText)
	if sig == "" {
		return body
	}
	cleaned := body
	for _, prefix := range []string{plainSignatureDivider + "\n", "--\n", "-- \n"} {
		block := prefix + sig
		cleaned = strings.ReplaceAll(cleaned, "\n\n"+block, "")
		cleaned = strings.ReplaceAll(cleaned, "\n"+block, "")
		cleaned = strings.ReplaceAll(cleaned, block, "")
	}
	return strings.TrimRight(cleaned, "\n")
}

// resolveDefaultAccountSignature 按指定发件邮箱的独立签名配置返回默认签名文本与启用状态。
func (m *MailModel) resolveDefaultAccountSignature(acctID string) (string, bool) {
	cfg, ok := m.AccountSignatureFor(acctID)
	if !ok || !cfg.Enabled {
		return "", false
	}
	txt := strings.TrimSpace(cfg.Text)
	if txt == "" {
		return "", false
	}
	return txt, true
}

func (m *MailModel) OpenCompose(to, subject, body string) {
	m.beginComposeSession()
	m.confirmSendPending.Set(false)
	m.composeTitle.Set("新建邮件")
	fromID := m.resolveComposeFromID("")
	m.composeFromID.Set(fromID)
	m.composeTo.Set(to)
	m.composeCc.Set("")
	m.composeCcExpanded.Set(false)
	m.CloseComposeContactPicker()
	m.composeSubject.Set(subject)
	sigText, sigOn := m.resolveDefaultAccountSignature(fromID)
	m.composeSigEnabled.Set(sigOn)
	m.composeSigText.Set(sigText)
	m.composeBody.Set(body)
	m.composeBodyHTML.Set("")
	m.composeMentionContext.Set("")
	m.composeEditorSeq.Set(m.composeEditorSeq.Peek() + 1)
	m.composeQuotedHeader.Set("")
	m.composeQuotedMeta.Set("")
	m.composeQuotedBody.Set("")
	m.composeQuotedHTML.Set("")
	m.composeIncludeQuote.Set(false)
	m.composeInReplyTo.Set("")
	m.composeReferences.Set("")
	m.composeThreadID.Set("")
	m.composeAttachments.Set(nil)
	m.composeDraftState.Set(ActionIdle)
	m.composeFromMenuOpen.Set(false)
	m.composeOpen.Set(true)
}

// SelectComposeAccount 在撰写/回复弹窗选择指定发件账号，并自动将独立签名块同步切换为新账号的签名。
func (m *MailModel) SelectComposeAccount(accountID string) {
	m.composeFromMenuOpen.Set(false)
	targetID := strings.TrimSpace(accountID)
	if targetID == "" {
		return
	}
	accts := m.accounts.Peek()
	if !hasAccountID(accts, targetID) {
		return
	}
	oldID := m.resolveComposeFromID(m.composeFromID.Peek())
	if targetID == oldID {
		return
	}
	m.composeFromID.Set(targetID)

	sigText, sigOn := m.resolveDefaultAccountSignature(targetID)
	m.composeSigEnabled.Set(sigOn)
	m.composeSigText.Set(sigText)
}

// CycleComposeAccount 在撰写/回复弹窗顺次切换发件账号，并自动将正文签名同步切换为新账号的独立签名。
func (m *MailModel) CycleComposeAccount() {
	accts := m.accounts.Peek()
	if len(accts) <= 1 {
		return
	}
	oldID := m.resolveComposeFromID(m.composeFromID.Peek())
	nextID := accts[0].ID
	for i, a := range accts {
		if a.ID == oldID {
			nextID = accts[(i+1)%len(accts)].ID
			break
		}
	}
	m.SelectComposeAccount(nextID)
}

func (m *MailModel) SendComposedEmail(asDraft bool) {
	if m.composeSending.Peek() || m.composeClosing ||
		m.composeSendState.Peek() == ActionSuccess || m.composeDraftState.Peek() == ActionSuccess ||
		m.draftAttachmentsBlocked() {
		return
	}
	toRaw := strings.TrimSpace(m.composeTo.Peek())
	if !asDraft && toRaw == "" {
		m.confirmSendPending.Set(false)
		m.Notify("请填写收件人邮箱")
		return
	}
	if !asDraft && m.confirmBeforeSend.Peek() && !m.confirmSendPending.Peek() {
		m.confirmSendPending.Set(true)
		return
	}
	// 富文本编辑器激活时，异步限时拉取最新快照后再发信，杜绝防抖窗口内漏发最后几个字且绝不阻塞主线程
	if m.onReadComposeEditorSnapshot != nil && m.composeEditorView.Peek() != nil {
		readSnap := m.onReadComposeEditorSnapshot
		opSessionID := m.composeSessionID
		m.confirmSendPending.Set(false)
		m.composeSending.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			htmlStr, plainStr, ok := readSnap(ctx)
			m.dispatch(func() {
				if m.composeSessionID != opSessionID || !m.composeOpen.Peek() {
					m.composeSending.Set(false)
					return
				}
				if ok {
					m.composeBodyHTML.Set(htmlStr)
					m.composeBody.Set(plainStr)
				}
				m.composeSending.Set(false)
				m.sendComposedEmailNow(asDraft)
			})
		}()
		return
	}
	m.sendComposedEmailNow(asDraft)
}

// 为 SMTP 握手留出基础时间，再按较慢的上行带宽和 Base64 开销估算传输时间。
func composeSendTimeout(attachments []mail.OutgoingAttachment) time.Duration {
	var size int64
	for _, att := range attachments {
		size += max(att.Size, 0)
	}
	return time.Minute + time.Duration(min(size/(96<<10), int64(14*60)))*time.Second
}

func (m *MailModel) sendComposedEmailNow(asDraft bool) {
	if m.composeSending.Peek() || m.composeClosing ||
		m.composeSendState.Peek() == ActionSuccess || m.composeDraftState.Peek() == ActionSuccess ||
		m.draftAttachmentsBlocked() {
		return
	}
	toRaw := strings.TrimSpace(m.composeTo.Peek())
	ccRaw := strings.TrimSpace(m.composeCc.Peek())
	sub := strings.TrimSpace(m.composeSubject.Peek())
	replyOnly := strings.TrimSpace(m.composeBody.Peek())
	replyHTML := strings.TrimSpace(m.composeBodyHTML.Peek())
	if replyOnly == "" && replyHTML != "" {
		replyOnly = strings.TrimSpace(mail.HTMLToPlainText(replyHTML))
		if replyOnly == "" && strings.Contains(strings.ToLower(replyHTML), "<img") {
			replyOnly = "[图片]"
		}
	}
	sigText := ""
	if m.composeSigEnabled.Peek() {
		sigText = strings.TrimSpace(m.composeSigText.Peek())
	}
	body := replyOnly
	if sigText != "" {
		body = appendSignatureBlock(body, sigText)
	}
	bodyHTML := ""

	// 组装发件内容：
	// - 纯文本版按标准引用拼接，供极少数纯文本客户端兜底（签名分割线采用清晰连续细横线而非 "--"）；
	// - 只要包含富文本正文、Markdown 语法、签名或引用原文，即自动构造标准 HTML 版并走 multipart/alternative 发送
	//   （含内嵌图片时自动升级 multipart/related + cid:），确保主流收件端稳定渲染表格、样式与截图。
	var qh, qm, qb, qHTML, qPlainForHTML string
	isForward := m.composeTitle.Peek() == "转发"
	if m.composeIncludeQuote.Peek() {
		qh = strings.TrimSpace(m.composeQuotedHeader.Peek())
		qm = strings.TrimSpace(m.composeQuotedMeta.Peek())
		qb = strings.TrimSpace(m.composeQuotedBody.Peek())
		qHTML = strings.TrimSpace(m.composeQuotedHTML.Peek())
		if qh != "" || qb != "" {
			var combined strings.Builder
			if body != "" {
				combined.WriteString(body)
				combined.WriteString("\n\n")
			}
			if qh != "" {
				combined.WriteString(qh)
				combined.WriteString("\n")
			}
			if isForward {
				combined.WriteString(qb)
			} else {
				for _, line := range strings.Split(qb, "\n") {
					combined.WriteString("> ")
					combined.WriteString(line)
					combined.WriteString("\n")
				}
			}
			body = strings.TrimSpace(combined.String())
		}
		if qHTML == "" && qb != "" {
			qPlainForHTML = qb
			if isForward && qm != "" && strings.HasPrefix(qPlainForHTML, qm) {
				qPlainForHTML = strings.TrimSpace(strings.TrimPrefix(qPlainForHTML, qm))
			}
		}
	}
	bodyHTML = mail.BuildComposedEmailHTMLRich(replyHTML, replyOnly, sigText, qh, qm, qHTML, qPlainForHTML, isForward)

	m.confirmSendPending.Set(false)
	if sub == "" {
		sub = "（无主题）"
	}
	toList := splitRecipients(toRaw)
	ccList := splitRecipients(ccRaw)

	fromID := strings.TrimSpace(m.composeFromID.Peek())
	accts := m.accounts.Peek()
	var fromAcct mail.AccountConfig
	for _, a := range accts {
		if a.ID == fromID {
			fromAcct = a
			break
		}
	}
	if fromAcct.ID == "" {
		if fromID != "" {
			// 原发件账号已被移除或失效时严禁静默回退 accts[0] 串号发信
			m.Notify("原发件账号已移除或失效，请重新选择发件账号")
			return
		}
		if len(accts) > 0 {
			for _, a := range accts {
				if a.IsDefault {
					fromAcct = a
					break
				}
			}
			if fromAcct.ID == "" {
				fromAcct = accts[0]
			}
		}
	}

	prevDraft := m.composeDraftSource
	if m.engine == nil || m.isDemoMode.Peek() || fromAcct.Provider == mail.ProviderDemo {
		role := mail.RoleSent
		msgTxt := "邮件已发送至 " + strings.Join(toList, ", ")
		if asDraft {
			role = mail.RoleDrafts
			msgTxt = "已保存至草稿箱"
		}
		m.appendLocalSent(fromAcct.ID, fromAcct.Label, fromAcct.ColorHex, toList, sub, body, bodyHTML, role)
		if prevDraft != nil {
			m.removeReplacedDraft(prevDraft, "")
		}
		if !asDraft {
			m.recordDemoSentContacts(toList, ccList)
		}
		m.composeFromMenuOpen.Set(false)
		m.composeOpen.Set(false)
		m.resetComposeFields()
		m.Notify(msgTxt)
		return
	}
	if fromAcct.ID == "" {
		m.Notify("请先添加邮箱账号后再发信")
		return
	}

	inReplyTo := strings.TrimSpace(m.composeInReplyTo.Peek())
	refs := strings.TrimSpace(m.composeReferences.Peek())
	threadID := strings.TrimSpace(m.composeThreadID.Peek())
	attachments := append([]mail.OutgoingAttachment(nil), m.composeAttachments.Peek()...)

	opSessionID := m.composeSessionID
	m.composeSending.Set(true)
	if asDraft {
		m.composeDraftState.Set(ActionPending)
	} else {
		m.composeSendState.Set(ActionPending)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), composeSendTimeout(attachments))
		defer cancel()
		sendHTML := bodyHTML
		if m.engine != nil && strings.Contains(sendHTML, mail.InlineImageRefPrefix) {
			sendHTML = m.engine.ExpandInlineImages(sendHTML)
		}
		req := mail.SendRequest{
			AccountID:   fromAcct.ID,
			To:          toList,
			Cc:          ccList,
			Subject:     sub,
			BodyText:    body,
			BodyHTML:    sendHTML,
			InReplyTo:   inReplyTo,
			References:  refs,
			ThreadID:    threadID,
			Attachments: attachments,
		}
		var (
			savedMsg *mail.Message
			err      error
		)
		// 附件选中后可能已被移动或清理，另存前再次确认，避免覆盖可恢复的旧草稿。
		for _, att := range attachments {
			if fi, statErr := os.Stat(att.Path); statErr != nil || !fi.Mode().IsRegular() {
				err = fmt.Errorf("请重新添加附件 %q", att.Filename)
				break
			}
		}
		if err == nil {
			if asDraft {
				savedMsg, err = m.engine.SaveDraft(ctx, req)
			} else {
				savedMsg, err = m.engine.Send(ctx, req)
			}
		}
		if err != nil {
			m.dispatch(func() {
				if m.composeSessionID != opSessionID {
					return
				}
				m.composeSending.Set(false)
				if asDraft {
					m.flashActionState(m.composeDraftState, ActionError, 2200*time.Millisecond)
				} else {
					m.flashActionState(m.composeSendState, ActionError, 2200*time.Millisecond)
				}
				m.Notify("操作失败：" + err.Error())
			})
			return
		}
		// 仅保存到本地时保留服务器原稿，避免另一设备失去可恢复的副本。
		if prevDraft != nil && (!asDraft || prevDraft.IsLocalDraft()) {
			keepID := ""
			if savedMsg != nil {
				keepID = savedMsg.ID
			}
			if prevDraft.ID != "" && prevDraft.ID != keepID {
				_ = m.engine.DeleteDraftMessage(ctx, *prevDraft)
			}
		}
		m.reloadFromEngine()
		m.dispatch(func() {
			if m.composeSessionID != opSessionID {
				return
			}
			m.composeSending.Set(false)
			m.composeClosing = true
			if asDraft {
				m.composeDraftState.Set(ActionSuccess)
				m.Notify("草稿已保存到本机")
				time.AfterFunc(500*time.Millisecond, func() {
					m.dispatch(func() {
						if m.composeSessionID != opSessionID {
							return
						}
						m.composeClosing = false
						m.composeDraftState.Set(ActionIdle)
						m.composeFromMenuOpen.Set(false)
						m.composeOpen.Set(false)
						m.resetComposeFields()
					})
				})
				return
			}
			// 先将发送胶囊丝滑切换为翠绿「已发送」态停留 650ms，期间保持 composeClosing 防重入，再柔和关闭撰写窗口
			m.composeSendState.Set(ActionSuccess)
			m.Notify("邮件已发送至 " + strings.Join(toList, ", "))
			time.AfterFunc(650*time.Millisecond, func() {
				m.dispatch(func() {
					if m.composeSessionID != opSessionID {
						return
					}
					m.composeClosing = false
					m.composeSendState.Set(ActionIdle)
					m.composeFromMenuOpen.Set(false)
					m.composeOpen.Set(false)
					m.resetComposeFields()
				})
			})
		})
	}()
}

func (m *MailModel) appendLocalSent(acctID, label, colorHex string, to []string, subject, body, bodyHTML string, role mail.FolderRole) {
	if colorHex == "" {
		colorHex = "#2563EB"
	}
	now := time.Now()
	toStr := strings.Join(to, ", ")
	if toStr == "" {
		toStr = "未指定收件人"
	}
	msg := mail.Message{
		ID:              fmt.Sprintf("local-%d", now.UnixNano()),
		RemoteID:        fmt.Sprintf("local-%d", now.UnixNano()),
		AccountID:       acctID,
		AccountLabel:    label,
		AccountColorHex: colorHex,
		Provider:        mail.ProviderDemo,
		FromName:        "我 → " + toStr,
		FromEmail:       "alex@studio.dev",
		To:              to,
		Subject:         subject,
		Snippet:         mail.BuildSnippet("", body, bodyHTML),
		BodyText:        body,
		BodyHTML:        bodyHTML,
		BodyFullLoaded:  true,
		Date:            now,
		FolderRole:      role,
		AvatarText:      "我",
		AvatarColorHex:  colorHex,
	}
	msg.AISummaryPoints, msg.QuickReplies = mail.BuildLocalSummary(&msg)
	cur := m.messages.Peek()
	next := make([]mail.Message, 0, len(cur)+1)
	next = append(next, msg)
	next = append(next, cur...)
	m.messages.Set(next)
}

// DownloadAndOpenAttachment 兼容保留：直接保存附件至用户下载目录。
func (m *MailModel) DownloadAndOpenAttachment(msg mail.Message, att mail.Attachment) {
	m.SaveAttachmentToDownloads(msg, att)
}

func sanitizeAttachmentFilename(raw string) string {
	stripped := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	name := filepath.Base(strings.ReplaceAll(stripped, "\\", "/"))
	if name == "" || name == "." || name == ".." {
		return "plume-attachment"
	}
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		`"`, "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" || clean == "." || clean == ".." {
		return "plume-attachment"
	}
	return clean
}

func defaultDownloadsDir() string {
	home, _ := os.UserHomeDir()
	dlDir := filepath.Join(home, "Downloads")
	_ = os.MkdirAll(dlDir, 0o755)
	return dlDir
}

func uniqueFilePath(dir, filename string) string {
	safe := sanitizeAttachmentFilename(filename)
	candidate := filepath.Join(dir, safe)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	ext := filepath.Ext(safe)
	stem := strings.TrimSuffix(safe, ext)
	for i := 1; i < 1000; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(next); os.IsNotExist(err) {
			return next
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, time.Now().Unix(), ext))
}

func (m *MailModel) attachmentKey(msg mail.Message, att mail.Attachment) string {
	return msg.ID + "\x00" + att.ID + "\x00" + att.Filename
}

func (m *MailModel) recordSavedAttachmentPath(msg mail.Message, att mail.Attachment, path string) {
	if path == "" {
		return
	}
	m.savedAttachMu.Lock()
	if m.savedAttachPaths == nil {
		m.savedAttachPaths = map[string]string{}
	}
	m.savedAttachPaths[m.attachmentKey(msg, att)] = path
	m.savedAttachMu.Unlock()
}

func (m *MailModel) lookupSavedAttachmentPath(msg mail.Message, att mail.Attachment) string {
	m.savedAttachMu.Lock()
	p := m.savedAttachPaths[m.attachmentKey(msg, att)]
	m.savedAttachMu.Unlock()
	if p == "" {
		return ""
	}
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

func (m *MailModel) attachmentCacheDir(msg mail.Message, att mail.Attachment) string {
	sum := sha1.Sum([]byte(m.attachmentKey(msg, att)))
	hash := hex.EncodeToString(sum[:8])
	base := ""
	if m.engine != nil && m.engine.Store() != nil {
		base = filepath.Join(m.engine.Store().AttachmentsDir(), hash)
	} else {
		base = filepath.Join(os.TempDir(), "plume-attachments", hash)
	}
	return base
}

// lookupCachedAttachmentPath 返回已存在且大小匹配的本地缓存附件路径，未命中返回空字符串。
func (m *MailModel) lookupCachedAttachmentPath(msg mail.Message, att mail.Attachment) string {
	safeName := sanitizeAttachmentFilename(att.Filename)
	cachePath := filepath.Join(m.attachmentCacheDir(msg, att), safeName)
	if info, err := os.Stat(cachePath); err == nil && !info.IsDir() {
		if att.Size <= 0 || info.Size() == att.Size {
			return cachePath
		}
	}
	return ""
}

// copyAttachmentFile 流式复制附件到目标路径，避免大文件整块读入内存；源与目标为同一文件时直接跳过。
func copyAttachmentFile(src, dst string) error {
	if srcInfo, err := os.Stat(src); err == nil {
		if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// ensureAttachmentCached 下载并缓存附件到本地，已命中同大小有效缓存时直接复用，避免重复拉取大附件。
// 仅用于「打开」「复制」等无明确目标路径的操作。
func (m *MailModel) ensureAttachmentCached(ctx context.Context, msg mail.Message, att mail.Attachment) (string, error) {
	if cached := m.lookupCachedAttachmentPath(msg, att); cached != "" {
		return cached, nil
	}
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		return "", errors.New("演示模式暂不支持下载真实附件")
	}
	data, err := m.engine.DownloadAttachment(ctx, msg.AccountID, msg.RemoteID, att.ID)
	if err != nil {
		return "", err
	}
	cacheDir := m.attachmentCacheDir(msg, att)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	cachePath := filepath.Join(cacheDir, sanitizeAttachmentFilename(att.Filename))
	if err := os.WriteFile(cachePath, data, 0o644); err != nil {
		return "", err
	}
	return cachePath, nil
}

// saveAttachmentToFile 将附件直接保存到 resolveTarget 返回的目标路径，不在缓存目录留存额外副本。
// 若此前因预览/打开已命中有效本地缓存，则直接复用缓存文件复制过去，避免重复拉取。
func (m *MailModel) saveAttachmentToFile(ctx context.Context, msg mail.Message, att mail.Attachment, resolveTarget func() string) (string, error) {
	if cached := m.lookupCachedAttachmentPath(msg, att); cached != "" {
		target := resolveTarget()
		if err := copyAttachmentFile(cached, target); err != nil {
			return "", fmt.Errorf("保存附件失败：%w", err)
		}
		m.recordSavedAttachmentPath(msg, att, target)
		return target, nil
	}
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		return "", errors.New("演示模式暂不支持下载真实附件")
	}
	data, err := m.engine.DownloadAttachment(ctx, msg.AccountID, msg.RemoteID, att.ID)
	if err != nil {
		return "", fmt.Errorf("下载附件失败：%w", err)
	}
	target := resolveTarget()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", fmt.Errorf("保存附件失败：%w", err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return "", fmt.Errorf("保存附件失败：%w", err)
	}
	m.recordSavedAttachmentPath(msg, att, target)
	return target, nil
}

// SaveAttachmentAs 弹出系统原生「另存为」对话框选择目标位置并保存附件（默认点击行为）。
func (m *MailModel) SaveAttachmentAs(msg mail.Message, att mail.Attachment) {
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		m.Notify("演示附件：" + att.Filename + "（连接真实邮箱后可选择位置保存）")
		return
	}
	safeName := sanitizeAttachmentFilename(att.Filename)
	go func() {
		target, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:            m.win,
			Title:             "保存附件",
			DefaultPath:       filepath.Join(defaultDownloadsDir(), safeName),
			CreateDirectories: true,
		})
		if err != nil {
			if errors.Is(err, mygo.ErrCanceled) {
				return
			}
			m.dispatch(func() { m.Notify("打开保存对话框失败：" + err.Error()) })
			return
		}
		target = strings.TrimSpace(target)
		if target == "" {
			return
		}
		m.dispatch(func() { m.Notify("正在保存附件：" + safeName) })
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		savedPath, err := m.saveAttachmentToFile(ctx, msg, att, func() string { return target })
		if err != nil {
			m.dispatch(func() { m.Notify(err.Error()) })
			return
		}
		savedBase := filepath.Base(savedPath)
		m.dispatch(func() {
			m.NotifyWithAction("已保存附件："+savedBase, "打开", func() {
				go func() { _ = mygo.Shell.OpenPath(savedPath) }()
			})
		})
	}()
}

// SaveAttachmentToDownloads 不弹窗直接将附件保存至用户「下载」目录（遇重名自动追加序号）。
func (m *MailModel) SaveAttachmentToDownloads(msg mail.Message, att mail.Attachment) {
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		m.Notify("演示附件：" + att.Filename + "（连接真实邮箱后可保存至下载目录）")
		return
	}
	safeName := sanitizeAttachmentFilename(att.Filename)
	m.Notify("正在保存至下载目录：" + safeName)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		savedPath, err := m.saveAttachmentToFile(ctx, msg, att, func() string {
			return uniqueFilePath(defaultDownloadsDir(), safeName)
		})
		if err != nil {
			m.dispatch(func() { m.Notify(err.Error()) })
			return
		}
		savedBase := filepath.Base(savedPath)
		m.dispatch(func() {
			m.NotifyWithAction("已保存至「下载」："+savedBase, "打开", func() {
				go func() { _ = mygo.Shell.OpenPath(savedPath) }()
			})
		})
	}()
}

// CopyAttachment 将附件下载到本地缓存并作为真实文件写入系统剪贴板（可直接粘贴到访达/资源管理器/聊天软件）。
func (m *MailModel) CopyAttachment(msg mail.Message, att mail.Attachment) {
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		m.Notify("演示附件：" + att.Filename + "（连接真实邮箱后可复制文件）")
		return
	}
	safeName := sanitizeAttachmentFilename(att.Filename)
	m.Notify("正在准备复制附件：" + safeName)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		localPath := m.lookupSavedAttachmentPath(msg, att)
		if localPath == "" {
			var err error
			localPath, err = m.ensureAttachmentCached(ctx, msg, att)
			if err != nil {
				m.dispatch(func() { m.Notify("复制附件失败：" + err.Error()) })
				return
			}
		}
		if err := mygo.Clipboard.WriteFiles(localPath); err != nil {
			m.dispatch(func() { m.Notify("写入系统剪贴板失败：" + err.Error()) })
			return
		}
		m.dispatch(func() { m.Notify("已复制附件「" + safeName + "」，可直接粘贴") })
	}()
}

// OpenAttachment 使用系统默认应用直接打开附件（未缓存时自动下载）。
func (m *MailModel) OpenAttachment(msg mail.Message, att mail.Attachment) {
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		m.Notify("演示附件：" + att.Filename + "（连接真实邮箱后可直接打开）")
		return
	}
	safeName := sanitizeAttachmentFilename(att.Filename)
	m.Notify("正在打开附件：" + safeName)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		localPath := m.lookupSavedAttachmentPath(msg, att)
		if localPath == "" {
			var err error
			localPath, err = m.ensureAttachmentCached(ctx, msg, att)
			if err != nil {
				m.dispatch(func() { m.Notify("打开附件失败：" + err.Error()) })
				return
			}
		}
		if err := mygo.Shell.OpenPath(localPath); err != nil {
			m.dispatch(func() { m.Notify("无法使用默认应用打开：" + err.Error()) })
		}
	}()
}

// RevealAttachmentInFolder 在访达/资源管理器中打开附件所在目录；若尚未保存到本地，则先保存至「下载」再定位选中。
func (m *MailModel) RevealAttachmentInFolder(msg mail.Message, att mail.Attachment) {
	if m.engine == nil || msg.Provider == mail.ProviderDemo {
		m.Notify("演示附件：" + att.Filename + "（连接真实邮箱后可打开所在目录）")
		return
	}
	if existing := m.lookupSavedAttachmentPath(msg, att); existing != "" {
		go mygo.Shell.ShowItemInFolder(existing)
		return
	}
	safeName := sanitizeAttachmentFilename(att.Filename)
	m.Notify("正在保存并定位附件：" + safeName)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		target, err := m.saveAttachmentToFile(ctx, msg, att, func() string {
			return uniqueFilePath(defaultDownloadsDir(), safeName)
		})
		if err != nil {
			m.dispatch(func() { m.Notify(err.Error()) })
			return
		}
		mygo.Shell.ShowItemInFolder(target)
	}()
}

func (m *MailModel) ResetFilters() {
	m.clearUnreadSticky()
	m.searchQuery.Set("")
	m.searchField.Set(mail.SearchFieldAll)
	m.localSearchField.Set(mail.SearchFieldAll)
	m.remoteSearchField.Set(mail.SearchFieldAll)
	m.activeScope.Set(ScopeQuick)
	m.activeAccountID.Set("")
	m.activeFolderID.Set("")
	m.activeFolderTxt.Set("")
	m.filterOnlyUnread.Set(false)
	m.filterOnlyAttach.Set(false)
	m.filterOnlyStar.Set(false)
	m.activeView.Set(ViewAllInbox)
	m.ensureSelectionVisible()
}

// --- 在线更新状态与策略控制 ---

func (m *MailModel) SetUpdatePolicy(policy string) {
	norm := normalizeUpdatePolicy(policy)
	if m.updatePolicy.Peek() == norm {
		return
	}
	m.updatePolicy.Set(norm)
	m.SavePrefs()
	if norm == UpdatePolicyAutoRestart {
		m.clearAutoRestartDismissed()
		if m.updateInstalledSig.Peek() {
			m.maybeScheduleAutoRestart(true)
			return
		}
		if m.updater != nil && m.updateNativeEnabledSig.Peek() &&
			strings.TrimSpace(m.updateAvailableSig.Peek()) != "" &&
			!m.updateDownloadingSig.Peek() {
			m.installNativeUpdate()
		}
		return
	}
	m.cancelAutoRestart(false)
}

func (m *MailModel) ToggleUpdateNoteVersion(ver string) {
	cur := m.updateExpandedVers.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	next[ver] = !next[ver]
	m.updateExpandedVers.Set(next)
}

func (m *MailModel) OpenLogDir() {
	if m.engine == nil || m.engine.Store() == nil {
		return
	}
	dir := filepath.Dir(m.engine.Store().LogPath())
	go func() {
		if err := mygo.Shell.OpenPath(dir); err != nil {
			m.dispatch(func() { m.Notify("无法打开日志目录：" + err.Error()) })
		}
	}()
}

func (m *MailModel) CopyDiagnosticsInfo() {
	curVer := strings.TrimPrefix(strings.TrimSpace(mygo.App.Version()), "v")
	if curVer == "" || curVer == "0.0.0" {
		curVer = strings.TrimPrefix(strings.TrimSpace(version.Version), "v")
	}
	info := fmt.Sprintf(
		"Plume v%s\nCommit: %s\nBuildDate: %s\nPlatform: %s/%s\nGo: %s",
		curVer, version.Commit, version.BuildDate, runtime.GOOS, runtime.GOARCH, runtime.Version(),
	)
	mygo.Clipboard.WriteText(info)
	m.Notify("已复制版本与环境信息")
}

func (m *MailModel) bindUpdater(u *UpdateManager) {
	m.updater = u
	st := u.Status()
	m.applyUpdateStatus(st)

	u.policyFn = func() string {
		// 后台更新检查定时协程通过原子快照读取更新策略，避免与主线程 Signal.Set 产生字符串数据竞争
		if pol := m.BackgroundSnapshot().UpdatePolicy; pol != "" {
			return pol
		}
		return UpdatePolicyManual
	}
	u.foundFn = func(s UpdateStatus) {
		m.dispatch(func() {
			m.applyUpdateStatus(s)
		})
	}
	u.availableFn = func(s UpdateStatus) {
		m.dispatch(func() {
			m.applyUpdateStatus(s)
			m.updateDownloadingSig.Set(true)
			m.updateDownloadedSig.Set(0)
			m.updateTotalSig.Set(0)
			m.updateMaxRatioSig.Set(0)
		})
	}
	u.progressFn = func(downloaded, total int64) {
		m.dispatch(func() {
			m.updateDownloadedSig.Set(downloaded)
			m.updateTotalSig.Set(total)
			if total > 0 {
				r := min(1.0, max(0.0, float64(downloaded)/float64(total)))
				if r > m.updateMaxRatioSig.Peek() {
					m.updateMaxRatioSig.Set(r)
				}
			}
		})
	}
	u.readyFn = func(s UpdateStatus) {
		m.dispatch(func() {
			m.updateDownloadingSig.Set(false)
			m.updateMaxRatioSig.Set(1.0)
			m.applyUpdateStatus(s)
			m.maybeScheduleAutoRestart(false)
		})
	}
	u.installFailFn = func() {
		m.dispatch(func() {
			m.updateDownloadingSig.Set(false)
			m.syncMenu()
		})
	}
}

func (m *MailModel) applyUpdateStatus(st UpdateStatus) {
	m.updateNativeEnabledSig.Set(st.Enabled)
	m.updateAvailableSig.Set(st.Available)
	m.updateInstalledSig.Set(st.Installed)
	m.updateInstalledVerSig.Set(st.InstalledVersion)
	m.updateCanReinstallSig.Set(st.CanReinstall)
	m.updateNotesSig.Set(st.Notes)
	m.syncMenu()
}

func (m *MailModel) readyUpdateVersion() string {
	if v := strings.TrimSpace(m.updateInstalledVerSig.Get()); v != "" {
		return v
	}
	return strings.TrimSpace(m.updateAvailableSig.Get())
}

func (m *MailModel) readyUpdateVersionPeek() string {
	if v := strings.TrimSpace(m.updateInstalledVerSig.Peek()); v != "" {
		return v
	}
	return strings.TrimSpace(m.updateAvailableSig.Peek())
}

// isAutoRestartBlocked 判断当前是否处于不宜中断的用户操作（写邮件、发信、配置账号或批量清空文件夹）。
func (m *MailModel) isAutoRestartBlocked() bool {
	return m.composeOpen.Peek() ||
		m.composeSending.Peek() ||
		m.imapBusy.Peek() ||
		m.clearFolderBusy.Peek()
}

func (m *MailModel) clearAutoRestartDismissed() {
	m.autoRestartMu.Lock()
	m.autoRestartDismissedVer = ""
	m.autoRestartMu.Unlock()
}

func (m *MailModel) cancelAutoRestartTimerLocked() {
	if m.autoRestartTimer != nil {
		m.autoRestartTimer.Stop()
		m.autoRestartTimer = nil
	}
	m.autoRestartScheduledVer = ""
	m.autoRestartSeq++
}

// cancelAutoRestart 取消当前已安排或延后的自动重启；dismissVersion 为 true 时记住当前就绪版本，避免后台周期重复触发。
func (m *MailModel) cancelAutoRestart(dismissVersion bool) {
	readyVer := m.readyUpdateVersionPeek()
	m.autoRestartMu.Lock()
	m.cancelAutoRestartTimerLocked()
	if dismissVersion && readyVer != "" {
		m.autoRestartDismissedVer = readyVer
	}
	m.autoRestartMu.Unlock()
	if m.updateAutoRestartState.Peek() != autoRestartStateNone {
		m.updateAutoRestartState.Set(autoRestartStateNone)
		m.syncMenu()
	}
}

// deferAutoRestartForCurrentUpdate 跳过当前已就绪版本的自动重启，保留策略不变，等待用户手动重启或下一新版本。
func (m *MailModel) deferAutoRestartForCurrentUpdate() {
	m.cancelAutoRestart(true)
}

// handleAutoRestartBusyChange 响应写邮件/发信/账号配置等阻塞状态变化：
// 进入阻塞态时立即暂停自动重启倒计时并转为延后态；退出阻塞态时若存在延后重启则自动恢复安排。
func (m *MailModel) handleAutoRestartBusyChange(busy bool) {
	if busy {
		if m.updateAutoRestartState.Peek() == autoRestartStateScheduled {
			m.autoRestartMu.Lock()
			m.cancelAutoRestartTimerLocked()
			m.autoRestartMu.Unlock()
			m.updateAutoRestartState.Set(autoRestartStateDeferred)
			m.syncMenu()
		}
		return
	}
	if m.updateAutoRestartState.Peek() == autoRestartStateDeferred {
		m.maybeScheduleAutoRestart(false)
	}
}

// maybeScheduleAutoRestart 在策略为「自动更新并重启」且更新已安装就绪时安排短暂缓冲后重启；
// 若用户正在写邮件或执行关键操作则自动转为延后态，待操作结束后再重启。
func (m *MailModel) maybeScheduleAutoRestart(force bool) {
	if normalizeUpdatePolicy(m.updatePolicy.Peek()) != UpdatePolicyAutoRestart ||
		!m.updateInstalledSig.Peek() ||
		m.updater == nil {
		m.cancelAutoRestart(false)
		return
	}
	readyVer := m.readyUpdateVersionPeek()
	if readyVer == "" {
		m.cancelAutoRestart(false)
		return
	}

	m.autoRestartMu.Lock()
	if !force && m.autoRestartDismissedVer == readyVer {
		m.autoRestartMu.Unlock()
		return
	}
	if m.isAutoRestartBlocked() {
		m.cancelAutoRestartTimerLocked()
		m.autoRestartMu.Unlock()
		if m.updateAutoRestartState.Peek() != autoRestartStateDeferred {
			m.updateAutoRestartState.Set(autoRestartStateDeferred)
			m.syncMenu()
		}
		return
	}
	if m.autoRestartTimer != nil && m.autoRestartScheduledVer == readyVer {
		m.autoRestartMu.Unlock()
		if m.updateAutoRestartState.Peek() != autoRestartStateScheduled {
			m.updateAutoRestartState.Set(autoRestartStateScheduled)
			m.syncMenu()
		}
		return
	}
	m.cancelAutoRestartTimerLocked()
	seq := m.autoRestartSeq
	m.autoRestartScheduledVer = readyVer
	delay := m.autoRestartDelay
	if delay <= 0 {
		delay = updateAutoRestartDelay
	}
	m.autoRestartTimer = time.AfterFunc(delay, func() {
		m.dispatch(func() {
			m.autoRestartMu.Lock()
			if m.autoRestartSeq != seq {
				m.autoRestartMu.Unlock()
				return
			}
			m.autoRestartTimer = nil
			m.autoRestartScheduledVer = ""
			m.autoRestartMu.Unlock()

			if normalizeUpdatePolicy(m.updatePolicy.Peek()) != UpdatePolicyAutoRestart || !m.updateInstalledSig.Peek() {
				m.updateAutoRestartState.Set(autoRestartStateNone)
				m.syncMenu()
				return
			}
			if m.isAutoRestartBlocked() {
				m.updateAutoRestartState.Set(autoRestartStateDeferred)
				m.syncMenu()
				return
			}
			m.updateAutoRestartState.Set(autoRestartStateNone)
			m.syncMenu()
			m.restartForUpdate()
		})
	})
	m.autoRestartMu.Unlock()

	m.updateAutoRestartState.Set(autoRestartStateScheduled)
	m.syncMenu()
}

func (m *MailModel) hasSupersedingUpdate() bool {
	if !m.updateInstalledSig.Get() {
		return false
	}
	avail := strings.TrimSpace(m.updateAvailableSig.Get())
	ready := strings.TrimSpace(m.updateInstalledVerSig.Get())
	return avail != "" && ready != "" && updater.CompareVersions(avail, ready) > 0
}

func (m *MailModel) resetComposeFields() {
	m.beginComposeSession()
	m.composeSending.Set(false)
	m.composeTo.Set("")
	m.composeCc.Set("")
	m.composeCcExpanded.Set(false)
	m.CloseComposeContactPicker()
	m.composeSubject.Set("")
	m.composeBody.Set("")
	m.composeBodyHTML.Set("")
	m.composeMentionContext.Set("")
	m.composeSigEnabled.Set(false)
	m.composeSigText.Set("")
	m.composeQuotedHeader.Set("")
	m.composeQuotedMeta.Set("")
	m.composeQuotedBody.Set("")
	m.composeQuotedHTML.Set("")
	m.composeAttachments.Set(nil)
}

// flashTransientMessage 展示成功提示横条并在指定时长后自动柔和清空，避免成功条永久常驻占位。
func (m *MailModel) flashTransientMessage(sig *myui.Signal[string], msg string, hold time.Duration) {
	if sig == nil {
		return
	}
	sig.Set(msg)
	if m.win == nil {
		return
	}
	time.AfterFunc(hold, func() {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.dispatch(func() {
			if sig.Peek() == msg {
				sig.Set("")
			}
		})
	})
}

// flashActionState 将动态过程胶囊短暂切换为成功/失败态，随后自动恢复至空闲态（一次性定时器，零轮询）。
func (m *MailModel) flashActionState(sig *myui.Signal[ActionBtnState], state ActionBtnState, hold time.Duration) {
	if sig == nil {
		return
	}
	sig.Set(state)
	if m.win == nil {
		return
	}
	time.AfterFunc(hold, func() {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.dispatch(func() {
			if sig.Peek() == state {
				sig.Set(ActionIdle)
			}
		})
	})
}

// flashExpandingConfirm 为 Expanding Button Group 提供点击后的原地绿色确认反馈（1.1s 自动收回）。
func (m *MailModel) flashExpandingConfirm(sig *myui.Signal[string], id string) {
	if sig == nil {
		return
	}
	sig.Set(id)
	if m.win == nil {
		return
	}
	time.AfterFunc(1100*time.Millisecond, func() {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.dispatch(func() {
			if sig.Peek() == id {
				sig.Set("")
			}
		})
	})
}

// flashToolbarConfirm 为阅读栏 Expanding Button Group 提供点击后的原地确认反馈（1.1s 自动收回）。
func (m *MailModel) flashToolbarConfirm(id string) {
	m.flashExpandingConfirm(m.toolbarConfirmID, id)
}

// flashListToolbarConfirm 为中栏顶部操作胶囊提供点击后的原地确认反馈（1.1s 自动收回）。
func (m *MailModel) flashListToolbarConfirm(id string) {
	m.flashExpandingConfirm(m.listToolbarConfirmID, id)
}

// flashSidebarConfirm 为左栏顶部刷新胶囊提供同步完成后的原地确认反馈（1.1s 自动收回）。
func (m *MailModel) flashSidebarConfirm(id string) {
	m.flashExpandingConfirm(m.sidebarConfirmID, id)
}

func (m *MailModel) checkUpdate() {
	if m.checkingUpdateSig.Peek() {
		return
	}
	m.checkingUpdateSig.Set(true)
	m.updateCheckState.Set(ActionPending)
	m.updateErrSig.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if m.updater != nil && m.updater.enabled() {
			st, err := m.updater.Check(ctx)
			m.dispatch(func() {
				m.checkingUpdateSig.Set(false)
				if err != nil {
					m.updateErrSig.Set(err.Error())
					m.flashActionState(m.updateCheckState, ActionError, 2200*time.Millisecond)
					return
				}
				m.applyUpdateStatus(st)
				m.flashActionState(m.updateCheckState, ActionSuccess, 1800*time.Millisecond)
			})
			return
		}
		res, err := updater.Check(ctx, version.GithubRepo, version.Version)
		m.dispatch(func() {
			m.checkingUpdateSig.Set(false)
			if err != nil {
				m.updateErrSig.Set(err.Error())
				m.flashActionState(m.updateCheckState, ActionError, 2200*time.Millisecond)
				return
			}
			m.updateResultSig.Set(res)
			m.flashActionState(m.updateCheckState, ActionSuccess, 1800*time.Millisecond)
			m.syncMenu()
		})
	}()
}

func (m *MailModel) installNativeUpdate() {
	if m.updater == nil || m.updateDownloadingSig.Peek() {
		return
	}
	m.updateDownloadingSig.Set(true)
	m.syncMenu()
	m.updateDownloadedSig.Set(0)
	m.updateTotalSig.Set(0)
	m.updateMaxRatioSig.Set(0)
	m.updateErrSig.Set("")
	go func() {
		st, err := m.updater.Install(context.Background())
		m.dispatch(func() {
			m.updateDownloadingSig.Set(false)
			if err != nil {
				m.updateErrSig.Set(err.Error())
				m.syncMenu()
				return
			}
			m.updateMaxRatioSig.Set(1.0)
			m.applyUpdateStatus(st)
			m.maybeScheduleAutoRestart(false)
		})
	}()
}

func (m *MailModel) cancelUpdateDownload() {
	if m.updater != nil {
		m.updater.CancelInstall()
	}
	m.updateDownloadingSig.Set(false)
	m.syncMenu()
}

func (m *MailModel) restartForUpdate() {
	if m.updater == nil {
		return
	}
	m.cancelAutoRestart(false)
	if err := m.updater.Restart(); err != nil {
		m.Notify(err.Error())
	}
}

func splitRecipients(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '，' || r == '；'
	})
	var out []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// accountSidebarTitle 统一返回账号在侧边栏及账号列表中的展示名称：优先使用「侧栏标签」，为空时依次回退发件人名称与邮箱地址。
func accountSidebarTitle(a mail.AccountConfig) string {
	if lbl := strings.TrimSpace(a.Label); lbl != "" {
		return lbl
	}
	if name := strings.TrimSpace(a.DisplayName); name != "" {
		return name
	}
	return a.Email
}

// foldersMapEqual 比较两个账号文件夹映射的展示结构与计数状态是否一致，用于过滤同步完成时无实质变化的响应式广播。
func foldersMapEqual(a, b map[string][]mail.Folder) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || len(va) != len(vb) {
			return false
		}
		for i := range va {
			if va[i].ID != vb[i].ID ||
				va[i].AccountID != vb[i].AccountID ||
				va[i].Name != vb[i].Name ||
				va[i].Role != vb[i].Role ||
				va[i].ColorHex != vb[i].ColorHex ||
				va[i].Unread != vb[i].Unread ||
				va[i].Total != vb[i].Total ||
				va[i].LastSyncedAt.IsZero() != vb[i].LastSyncedAt.IsZero() {
				return false
			}
		}
	}
	return true
}

// writeClipboardText 安全写入系统剪贴板（支持测试注入并避免无头单测在未启动主循环时阻塞）。
func (m *MailModel) writeClipboardText(text string) {
	if m != nil && m.onClipboardWriteText != nil {
		m.onClipboardWriteText(text)
		return
	}
	if m != nil && m.win == nil {
		return
	}
	mygo.Clipboard.WriteText(text)
}

// CopyToClipboard 将文本复制到系统剪贴板并弹出轻提示。
func (m *MailModel) CopyToClipboard(text, label string) {
	txt := strings.TrimSpace(text)
	if txt == "" {
		return
	}
	m.writeClipboardText(txt)
	m.Notify("已复制" + label)
}

// ExtractVerificationCodeFor 本地识别单封邮件中的一次性验证码；若内存中暂无正文则按需读取外置正文兜底。
func (m *MailModel) ExtractVerificationCodeFor(msg mail.Message) string {
	if code := mail.ExtractMessageVerificationCode(msg); code != "" {
		return code
	}
	if m == nil {
		return ""
	}
	bodyText := msg.BodyText
	if bodyText == "" && msg.HasText() {
		bodyText = m.ResolveMessageText(msg)
	}
	bodyHTML := msg.BodyHTML
	if bodyText == "" && bodyHTML == "" && msg.HasHTML() {
		bodyHTML = m.ResolveMessageHTMLForRender(msg)
	}
	if bodyText == msg.BodyText && bodyHTML == msg.BodyHTML {
		return ""
	}
	return mail.ExtractVerificationCode(msg.Subject, bodyText, bodyHTML, msg.Snippet)
}

// CopyVerificationCode 仅将识别到的验证码本身写入系统剪贴板；
// 有原地「已复制」绿态反馈（scopeKey 非空）时不再重复弹右下角 Toast，避免双重提示干扰。
func (m *MailModel) CopyVerificationCode(scopeKey, code string) {
	code = strings.TrimSpace(code)
	if code == "" {
		return
	}
	m.writeClipboardText(code)
	if scopeKey != "" && m.otpCopiedKey != nil {
		m.otpCopiedKey.Set(scopeKey)
		if m.win != nil {
			time.AfterFunc(1800*time.Millisecond, func() {
				select {
				case <-m.stopCh:
					return
				default:
				}
				m.dispatch(func() {
					if m.otpCopiedKey.Peek() == scopeKey {
						m.otpCopiedKey.Set("")
					}
				})
			})
		}
		return
	}
	m.Notify("已复制验证码 " + code)
}

// ToggleReadByID 切换指定邮件（或多选邮件）的已读/未读状态并双向同步云端。
func (m *MailModel) ToggleReadByID(msg mail.Message) {
	targets := m.TargetMessagesFor(msg)
	if len(targets) == 0 {
		return
	}
	nextUnread := !msg.Unread
	m.SetMessagesRead(targets, !nextUnread)
}

// SetMessagesRead 批量设置邮件（含跨目录同 MessageID 副本）的已读或未读状态并按账号批量异步同步云端。
func (m *MailModel) SetMessagesRead(targets []mail.Message, read bool) {
	if len(targets) == 0 {
		return
	}
	type msgIDKey struct {
		acctID string
		msgID  string
	}
	idSet := make(map[string]bool, len(targets))
	msgIDSet := make(map[msgIDKey]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
		if mid := strings.TrimSpace(t.MessageID); mid != "" {
			msgIDSet[msgIDKey{acctID: t.AccountID, msgID: mid}] = true
		}
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	expandedTargets := make([]mail.Message, 0, len(targets))
	matchedIDs := make(map[string]bool, len(targets))
	wantUnread := !read
	var delta folderCountDeltaTracker
	for i := range next {
		match := idSet[next[i].ID]
		if !match {
			if mid := strings.TrimSpace(next[i].MessageID); mid != "" {
				match = msgIDSet[msgIDKey{acctID: next[i].AccountID, msgID: mid}]
			}
		}
		if match {
			before := next[i]
			next[i].Unread = wantUnread
			after := next[i]
			delta.recordTransition(&before, &after)
			matchedIDs[next[i].ID] = true
			expandedTargets = append(expandedTargets, after)
		}
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	if read {
		m.removeUnreadSticky(matchedIDs)
	}
	if len(expandedTargets) == 0 {
		expandedTargets = targets
	}
	m.setReadBatchLocalByAccount(expandedTargets, read)
	m.syncReadTargetsRemoteState(expandedTargets, read)
	if len(targets) > 1 {
		if read {
			m.Notify(fmt.Sprintf("已将 %d 封邮件标记为已读", len(targets)))
		} else {
			m.Notify(fmt.Sprintf("已将 %d 封邮件标记为未读", len(targets)))
		}
		return
	}
	if read {
		m.Notify("已标记为已读")
	} else {
		m.Notify("已标记为未读")
	}
}

// ToggleStarByID 切换指定邮件（或多选邮件）的红旗/星标状态并双向同步云端。
func (m *MailModel) ToggleStarByID(msg mail.Message) {
	targets := m.TargetMessagesFor(msg)
	if len(targets) == 0 {
		return
	}
	nextStar := !msg.Starred
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	for i := range next {
		if idSet[next[i].ID] {
			next[i].Starred = nextStar
		}
	}
	m.messages.Set(next)
	if m.engine != nil {
		byAcct := groupBatchRemoteIDsByAccount(targets)
		if len(byAcct) > 0 {
			go func() {
				for acctID, rids := range byAcct {
					ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
					if err := m.engine.SetStarredBatch(ctx, acctID, rids, nextStar); err != nil {
						log.Printf("[mail] 批量同步远端红旗状态失败 (account=%s count=%d): %v", acctID, len(rids), err)
					}
					cancel()
				}
			}()
		}
	}
	if len(targets) > 1 {
		if nextStar {
			m.Notify(fmt.Sprintf("已为 %d 封邮件添加红旗标记", len(targets)))
		} else {
			m.Notify(fmt.Sprintf("已取消 %d 封邮件的红旗标记", len(targets)))
		}
		return
	}
	if nextStar {
		m.Notify("已添加红旗标记")
	} else {
		m.Notify("已取消红旗标记")
	}
}

// ArchiveMessages 归档单封或当前多选的全部邮件。
func (m *MailModel) ArchiveMessages(primary mail.Message) {
	targets := m.TargetMessagesFor(primary)
	if len(targets) <= 1 {
		if primary.ID != "" {
			m.ArchiveMessage(primary.ID)
		}
		return
	}
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	var delta folderCountDeltaTracker
	for i := range next {
		if idSet[next[i].ID] {
			before := next[i]
			next[i].Archived = true
			after := next[i]
			delta.recordTransition(&before, &after)
		}
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	m.ClearMultiSelection()
	m.ensureSelectionVisible()
	if m.engine != nil {
		byAcct := groupBatchRemoteIDsByAccount(targets)
		if len(byAcct) > 0 {
			go func() {
				for acctID, rids := range byAcct {
					ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
					if err := m.engine.ArchiveBatch(ctx, acctID, rids); err != nil {
						log.Printf("[mail] 批量归档远端同步失败 (account=%s count=%d): %v", acctID, len(rids), err)
					}
					cancel()
				}
			}()
		}
	}
	m.Notify(fmt.Sprintf("已归档 %d 封邮件", len(targets)))
}

func groupBatchRemoteIDsByAccount(targets []mail.Message) map[string][]string {
	var byAcct map[string][]string
	for _, t := range targets {
		if t.Provider == mail.ProviderDemo || t.AccountID == "" || t.RemoteID == "" {
			continue
		}
		if byAcct == nil {
			byAcct = make(map[string][]string)
		}
		byAcct[t.AccountID] = append(byAcct[t.AccountID], t.RemoteID)
	}
	return byAcct
}

// DeleteMessages 将单封或当前多选的全部邮件移至废纸篓。
func (m *MailModel) DeleteMessages(primary mail.Message) {
	targets := m.TargetMessagesFor(primary)
	if len(targets) <= 1 {
		if primary.ID != "" {
			m.DeleteMessage(primary.ID)
		}
		return
	}
	m.deleteMessageListInternal(targets, true)
}

// deleteMessageListInternal 将指定邮件集合移至废纸篓（支持可选清理主列表多选态，供主列表与往来邮件弹窗共用）。
func (m *MailModel) deleteMessageListInternal(targets []mail.Message, clearMainMultiSel bool) {
	if len(targets) == 0 {
		return
	}
	if len(targets) == 1 {
		if targets[0].ID != "" {
			m.DeleteMessage(targets[0].ID)
			if clearMainMultiSel {
				m.ClearMultiSelection()
			}
		}
		return
	}
	snap := m.captureSelectionSnapshot()
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, 0, len(cur))
	var delta folderCountDeltaTracker
	for _, item := range cur {
		if idSet[item.ID] {
			before := item
			// 若原邮件已在废纸篓中，直接从本地列表移除（与云端 Trash 行为一致）
			if item.Deleted || item.FolderRole == mail.RoleTrash {
				delta.recordTransition(&before, nil)
				continue
			}
			item.Deleted = true
			item.Archived = false
			item.FolderRole = mail.RoleTrash
			if trashID := m.accountFolderIDByRole(item.AccountID, mail.RoleTrash); trashID != "" {
				item.FolderIDs = []string{trashID}
			} else {
				item.FolderIDs = nil
			}
			after := item
			delta.recordTransition(&before, &after)
		}
		next = append(next, item)
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	if clearMainMultiSel {
		m.ClearMultiSelection()
	}
	m.selectNextAfterRemoval(snap, idSet)
	if m.engine != nil {
		cpTargets := append([]mail.Message(nil), targets...)
		// 同步登记在途删除保护，彻底封死 goroutine 启动到云端批量删除完成期间 IMAP IDLE / 定时同步回刷导致的闪回
		delSeq := m.engine.BeginPendingTrash(cpTargets)
		go func() {
			defer m.engine.EndPendingDeletes(cpTargets, delSeq)
			timeout := max(45*time.Second, time.Duration(len(cpTargets)/100+2)*25*time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			go func() {
				select {
				case <-m.stopCh:
					cancel()
				case <-ctx.Done():
				}
			}()
			_, failedCount, touchedAccts := m.engine.TrashMessagesBatch(ctx, cpTargets, nil)
			m.engine.EndPendingDeletes(cpTargets, delSeq)
			for _, acctID := range touchedAccts {
				m.syncAccountTrashFolderSilent(acctID)
			}
			if failedCount > 0 {
				m.reloadFromEngine()
				m.dispatch(func() {
					m.Notify(fmt.Sprintf("%d 封邮件移至废纸篓失败，请稍后重试", failedCount))
				})
			}
		}()
	}
	m.Notify(fmt.Sprintf("已将 %d 封邮件移至废纸篓", len(targets)))
}

// RestoreMenuLabel 返回废纸篓右键菜单的恢复文案：
// 若记录了原所在非收件箱目录（且单封操作），显示「移回「原目录」」；多选时显示「移回原位置」；无记录或原属收件箱时显示「移回收件箱」。
func (m *MailModel) RestoreMenuLabel(primary mail.Message) string {
	targets := m.TargetMessagesFor(primary)
	if len(targets) > 1 {
		hasCustomOrigin := false
		for _, t := range targets {
			if fid, _ := m.restoreTargetFor(t); fid != "" && !strings.EqualFold(fid, "INBOX") {
				hasCustomOrigin = true
				break
			}
		}
		if hasCustomOrigin {
			return "移回原位置"
		}
		return "移回收件箱"
	}
	fid, fname := m.restoreTargetFor(primary)
	if fid != "" && !strings.EqualFold(fid, "INBOX") && fname != "" {
		return "移回「" + fname + "」"
	}
	return "移回收件箱"
}

func (m *MailModel) restoreTargetFor(msg mail.Message) (folderID string, folderName string) {
	if m.engine != nil && msg.Provider != mail.ProviderDemo {
		return m.engine.RestoreTargetFor(msg)
	}
	return "INBOX", "收件箱"
}

func (m *MailModel) accountFolderRoleByID(acctID, folderID string) mail.FolderRole {
	if strings.EqualFold(strings.TrimSpace(folderID), "INBOX") {
		return mail.RoleInbox
	}
	for _, f := range m.foldersByAcct.Peek()[acctID] {
		if f.ID == folderID {
			return f.Role
		}
	}
	return mail.RoleCustom
}

// RestoreMessages 将废纸篓中的单封或多选邮件还原到原所在目录（无记录时自动移回收件箱）。
func (m *MailModel) RestoreMessages(primary mail.Message) {
	targets := m.TargetMessagesFor(primary)
	if len(targets) == 0 {
		return
	}
	type restorePlan struct {
		msg        mail.Message
		folderID   string
		folderName string
		role       mail.FolderRole
	}
	planByID := make(map[string]restorePlan, len(targets))
	plans := make([]restorePlan, 0, len(targets))
	for _, t := range targets {
		fid, fname := m.restoreTargetFor(t)
		if fid == "" {
			fid = "INBOX"
			fname = "收件箱"
		}
		p := restorePlan{
			msg:        t,
			folderID:   fid,
			folderName: fname,
			role:       m.accountFolderRoleByID(t.AccountID, fid),
		}
		planByID[t.ID] = p
		plans = append(plans, p)
	}

	cur := m.messages.Peek()
	next := make([]mail.Message, 0, len(cur))
	var delta folderCountDeltaTracker
	for _, item := range cur {
		if p, ok := planByID[item.ID]; ok {
			before := item
			item.Deleted = false
			item.Archived = p.role == mail.RoleArchive
			item.FolderRole = p.role
			item.FolderIDs = []string{p.folderID}
			after := item
			delta.recordTransition(&before, &after)
		}
		next = append(next, item)
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	m.ClearMultiSelection()
	m.ensureSelectionVisible()

	if m.engine != nil {
		cpPlans := append([]restorePlan(nil), plans...)
		go func() {
			type syncKey struct{ acctID, folderID string }
			syncFolders := map[syncKey]bool{}
			failedCount := 0
			for _, p := range cpPlans {
				if p.msg.Provider == mail.ProviderDemo {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				destID, _, err := m.engine.RestoreMessage(ctx, p.msg)
				cancel()
				if err != nil {
					failedCount++
					log.Printf("[mail] 还原废纸篓邮件失败 (%s): %s", p.msg.ID, applog.Sanitize(err.Error()))
					continue
				}
				if destID != "" {
					syncFolders[syncKey{p.msg.AccountID, destID}] = true
				}
				// 后台协程直接走带锁的引擎查废纸篓目录，不无锁读 UI Signal
				if trashID := m.engine.FolderIDByRole(p.msg.AccountID, mail.RoleTrash); trashID != "" {
					syncFolders[syncKey{p.msg.AccountID, trashID}] = true
				}
			}
			for sk := range syncFolders {
				m.syncFolderAfterMoveSilent(sk.acctID, sk.folderID)
			}
			if failedCount > 0 {
				m.dispatch(func() {
					m.Notify(fmt.Sprintf("%d 封邮件移回失败，请稍后重试", failedCount))
				})
			}
		}()
	}

	if len(plans) == 1 {
		if strings.EqualFold(plans[0].folderID, "INBOX") {
			m.Notify("已移回收件箱")
		} else {
			m.Notify("已移回「" + plans[0].folderName + "」")
		}
		return
	}
	m.Notify(fmt.Sprintf("已移回 %d 封邮件", len(plans)))
}

// PermanentDeleteMessages 彻底永久删除单封或当前多选的全部邮件（立即从本地移除并同步云端 EXPUNGE）。
func (m *MailModel) PermanentDeleteMessages(primary mail.Message) {
	m.permanentDeleteMessageListInternal(m.TargetMessagesFor(primary), true)
}

// PermanentDeleteMessageByID 仅彻底永久删除指定 ID 的单封邮件，不影响主列表多选状态（供托盘快速删除使用）。
func (m *MailModel) PermanentDeleteMessageByID(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	for _, msg := range m.messages.Peek() {
		if msg.ID == id {
			m.permanentDeleteMessageListInternal([]mail.Message{msg}, false)
			return
		}
	}
}

// permanentDeleteMessageListInternal 彻底永久删除指定邮件集合（支持可选清理主列表多选态，供主列表与往来邮件弹窗共用）。
func (m *MailModel) permanentDeleteMessageListInternal(targets []mail.Message, clearMainMultiSel bool) {
	if len(targets) == 0 {
		return
	}
	snap := m.captureSelectionSnapshot()
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	kept := make([]mail.Message, 0, len(cur))
	var delta folderCountDeltaTracker
	for _, item := range cur {
		if !idSet[item.ID] {
			kept = append(kept, item)
		} else {
			before := item
			delta.recordTransition(&before, nil)
		}
	}
	m.messages.Set(kept)
	m.applyFolderCountDeltas(&delta)
	if clearMainMultiSel {
		m.ClearMultiSelection()
	}
	m.selectNextAfterRemoval(snap, idSet)
	if m.engine != nil {
		cpTargets := append([]mail.Message(nil), targets...)
		// 同步登记在途彻底删除保护，避免远端批量 EXPUNGE 执行期间并发同步把待删邮件重新刷回列表
		delSeq := m.engine.BeginPendingPermanentDelete(cpTargets)
		go func() {
			defer m.engine.EndPendingDeletes(cpTargets, delSeq)
			timeout := max(45*time.Second, time.Duration(len(cpTargets)/100+2)*25*time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			go func() {
				select {
				case <-m.stopCh:
					cancel()
				case <-ctx.Done():
				}
			}()
			_, failedCount := m.engine.PermanentDeleteMessagesBatch(ctx, cpTargets, nil)
			m.engine.EndPendingDeletes(cpTargets, delSeq)
			if failedCount > 0 {
				m.reloadFromEngine()
				m.dispatch(func() {
					m.Notify(fmt.Sprintf("%d 封邮件彻底删除失败，请稍后重试", failedCount))
				})
			}
		}()
	}
	if len(targets) > 1 {
		m.Notify(fmt.Sprintf("已彻底删除 %d 封邮件", len(targets)))
	} else {
		m.Notify("已彻底删除该邮件")
	}
}

// MarkMessagesSpam 将单封或当前多选邮件标为「垃圾邮件」并移入垃圾箱。
func (m *MailModel) MarkMessagesSpam(primary mail.Message) {
	targets := m.TargetMessagesFor(primary)
	if len(targets) == 0 {
		return
	}
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	var delta folderCountDeltaTracker
	for i := range next {
		if idSet[next[i].ID] {
			before := next[i]
			next[i].Unread = false
			next[i].FolderRole = mail.RoleSpam
			next[i].Archived = false
			after := next[i]
			delta.recordTransition(&before, &after)
		}
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	m.ClearMultiSelection()
	m.ensureSelectionVisible()
	if m.engine != nil {
		cpTargets := append([]mail.Message(nil), targets...)
		go func() {
			for _, t := range cpTargets {
				if t.Provider == mail.ProviderDemo {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				if _, err := m.engine.MarkSpam(ctx, t); err != nil {
					log.Printf("[mail] 标为垃圾邮件失败 (%s): %s", t.ID, applog.Sanitize(err.Error()))
				}
				cancel()
			}
			m.reloadFromEngine()
		}()
	}
	if len(targets) > 1 {
		m.Notify(fmt.Sprintf("已将 %d 封邮件标为垃圾邮件", len(targets)))
	} else {
		m.Notify("已标为垃圾邮件")
	}
}

// MarkMessagesPromotion 将单封或当前多选邮件标为「推广邮件」并移出收件箱（有广告/推广目录则移入，否则归档）。
func (m *MailModel) MarkMessagesPromotion(primary mail.Message) {
	targets := m.TargetMessagesFor(primary)
	if len(targets) == 0 {
		return
	}
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	var delta folderCountDeltaTracker
	for i := range next {
		if idSet[next[i].ID] {
			before := next[i]
			next[i].Unread = false
			next[i].Archived = true
			after := next[i]
			delta.recordTransition(&before, &after)
		}
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	m.ClearMultiSelection()
	m.ensureSelectionVisible()
	if m.engine != nil {
		cpTargets := append([]mail.Message(nil), targets...)
		go func() {
			for _, t := range cpTargets {
				if t.Provider == mail.ProviderDemo {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				if _, err := m.engine.MarkPromotion(ctx, t); err != nil {
					log.Printf("[mail] 标为推广邮件失败 (%s): %s", t.ID, applog.Sanitize(err.Error()))
				}
				cancel()
			}
			m.reloadFromEngine()
		}()
	}
	if len(targets) > 1 {
		m.Notify(fmt.Sprintf("已将 %d 封邮件标为推广邮件", len(targets)))
	} else {
		m.Notify("已标为推广邮件")
	}
}

// RefreshLocalStorageStats 刷新本机缓存与日志磁盘占用统计。
func (m *MailModel) RefreshLocalStorageStats() {
	if m.engine == nil || m.engine.Store() == nil {
		return
	}
	st := m.engine.Store()
	m.storageStats.Set(mail.InspectLocalStorageDirs(st.CacheDir(), st.LogsDir()))
}

// OpenLocalCacheDir 在系统文件管理器中打开本地邮件缓存目录。
func (m *MailModel) OpenLocalCacheDir() {
	if m.engine == nil || m.engine.Store() == nil {
		m.Notify("演示模式下无本地缓存目录")
		return
	}
	dir := m.engine.Store().CacheDir()
	m.openLocalDirectory(dir, "缓存目录")
}

// OpenLocalLogsDir 在系统文件管理器中打开本地运行日志目录。
func (m *MailModel) OpenLocalLogsDir() {
	if m.engine == nil || m.engine.Store() == nil {
		m.Notify("演示模式下无本地日志目录")
		return
	}
	dir := m.engine.Store().LogsDir()
	m.openLocalDirectory(dir, "日志目录")
}

func (m *MailModel) openLocalDirectory(dir, label string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		m.Notify("未找到" + label)
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		m.Notify("无法访问" + label + "：" + err.Error())
		return
	}
	go func() {
		if err := mygo.Shell.OpenPath(dir); err != nil {
			m.dispatch(func() {
				m.Notify("打开" + label + "失败：" + err.Error())
			})
		}
	}()
}

// ClearLocalCacheNow 清除本地离线邮件缓存（保留账号与凭据），释放磁盘空间。
func (m *MailModel) ClearLocalCacheNow() {
	if m.engine == nil || m.demoLocked || m.isDemoMode.Peek() {
		m.Notify("演示模式下无本地磁盘缓存")
		return
	}
	err := m.engine.ClearLocalCache()
	m.reloadFromEngine()
	m.RefreshLocalStorageStats()
	if err != nil {
		m.flashActionState(m.cacheClearState, ActionError, 2200*time.Millisecond)
		m.Notify("缓存清理未完成，请稍后重试")
		return
	}
	m.flashActionState(m.cacheClearState, ActionSuccess, 1800*time.Millisecond)
	m.Notify("已清空本地邮件缓存，点击刷新可随时重新同步")
}

// ClearLocalLogsNow 清理本地历史运行日志释放磁盘空间。
func (m *MailModel) ClearLocalLogsNow() {
	if m.engine == nil || m.engine.Store() == nil {
		return
	}
	freed, err := mail.ClearLocalLogsDir(m.engine.Store().LogsDir())
	m.RefreshLocalStorageStats()
	if err != nil {
		m.flashActionState(m.logClearState, ActionError, 2000*time.Millisecond)
		m.Notify("清理日志失败：" + err.Error())
		return
	}
	m.flashActionState(m.logClearState, ActionSuccess, 1800*time.Millisecond)
	m.Notify("已清理本地日志，释放 " + mail.FormatByteSize(freed))
}

// CleanupSummaryNow 根据当前清理筛选条件响应式计算命中的候选邮件清单与可释放空间。
func (m *MailModel) CleanupSummaryNow() mail.CleanupSummary {
	minMB := m.cleanupMinSizeMB.Get()
	if minMB <= 0 {
		minMB = 1
	}
	return mail.FilterCleanupCandidates(m.messages.Get(), mail.CleanupFilter{
		AccountID:     m.cleanupAccountID.Get(),
		Mode:          m.cleanupMode.Get(),
		MinSizeBytes:  int64(minMB) * 1024 * 1024,
		OlderThanDays: m.cleanupOlderDays.Get(),
		SkipStarred:   m.cleanupSkipStarred.Get(),
	})
}

// ToggleCleanupSelect 切换清理清单中单封邮件的勾选状态。
func (m *MailModel) ToggleCleanupSelect(id string) {
	m.cleanupConfirmPerm.Set(false)
	cur := m.cleanupSelectedIDs.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	m.cleanupSelectedIDs.Set(next)
}

// SelectAllCleanupCandidates 全选或取消全选当前命中的全部清理候选邮件。
func (m *MailModel) SelectAllCleanupCandidates(selectAll bool) {
	m.cleanupConfirmPerm.Set(false)
	if !selectAll {
		m.cleanupSelectedIDs.Set(map[string]bool{})
		return
	}
	minMB := m.cleanupMinSizeMB.Peek()
	if minMB <= 0 {
		minMB = 1
	}
	sum := mail.FilterCleanupCandidates(m.messages.Peek(), mail.CleanupFilter{
		AccountID:     m.cleanupAccountID.Peek(),
		Mode:          m.cleanupMode.Peek(),
		MinSizeBytes:  int64(minMB) * 1024 * 1024,
		OlderThanDays: m.cleanupOlderDays.Peek(),
		SkipStarred:   m.cleanupSkipStarred.Peek(),
	})
	next := make(map[string]bool, len(sum.Candidates))
	for _, c := range sum.Candidates {
		next[c.Message.ID] = true
	}
	m.cleanupSelectedIDs.Set(next)
}

// ExecuteCleanup 对已勾选的候选邮件执行批量清理：permanent=false 移至废纸篓，permanent=true 云端彻底删除释放配额。
func (m *MailModel) ExecuteCleanup(permanent bool) {
	if m.cleanupRunning.Peek() {
		return
	}
	sel := m.cleanupSelectedIDs.Peek()
	if len(sel) == 0 {
		m.Notify("请先勾选要清理的邮件")
		return
	}
	if permanent && !m.cleanupConfirmPerm.Peek() {
		m.cleanupConfirmPerm.Set(true)
		return
	}
	m.cleanupConfirmPerm.Set(false)

	// 收集勾选的目标邮件
	var targets []mail.Message
	var totalBytes int64
	for _, msg := range m.messages.Peek() {
		if sel[msg.ID] {
			targets = append(targets, msg)
			sz, _ := mail.EstimateMessageBytes(msg)
			totalBytes += sz
		}
	}
	if len(targets) == 0 {
		m.Notify("未找到待清理的邮件")
		return
	}

	if m.engine == nil || m.isDemoMode.Peek() {
		snap := m.captureSelectionSnapshot()
		cur := m.messages.Peek()
		kept := make([]mail.Message, 0, len(cur))
		var delta folderCountDeltaTracker
		for _, msg := range cur {
			if sel[msg.ID] {
				before := msg
				if !permanent {
					msg.Deleted = true
					msg.Archived = false
					msg.FolderRole = mail.RoleTrash
					if trashID := m.accountFolderIDByRole(msg.AccountID, mail.RoleTrash); trashID != "" {
						msg.FolderIDs = []string{trashID}
					} else {
						msg.FolderIDs = nil
					}
					after := msg
					delta.recordTransition(&before, &after)
					kept = append(kept, after)
				} else {
					delta.recordTransition(&before, nil)
				}
				continue
			}
			kept = append(kept, msg)
		}
		m.messages.Set(kept)
		m.applyFolderCountDeltas(&delta)
		m.cleanupSelectedIDs.Set(map[string]bool{})
		m.selectNextAfterRemoval(snap, sel)
		m.Notify(fmt.Sprintf("已清理 %d 封邮件，预计释放 %s", len(targets), mail.FormatByteSize(totalBytes)))
		return
	}

	m.cleanupRunning.Set(true)
	targetStateSig := m.cleanupTrashState
	if permanent {
		targetStateSig = m.cleanupPermState
	}
	targetStateSig.Set(ActionPending)
	m.cleanupProgressText.Set(fmt.Sprintf("正在清理 0 / %d…", len(targets)))
	go func() {
		timeout := max(60*time.Second, time.Duration(len(targets)/100+2)*30*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		go func() {
			select {
			case <-m.stopCh:
				cancel()
			case <-ctx.Done():
			}
		}()

		onProgress := func(curDone int) {
			m.dispatch(func() {
				m.cleanupProgressText.Set(fmt.Sprintf("正在清理 %d / %d…", curDone, len(targets)))
			})
		}

		var (
			done         int
			failed       int
			touchedAccts []string
		)
		if permanent {
			done, failed = m.engine.PermanentDeleteMessagesBatch(ctx, targets, onProgress)
		} else {
			done, failed, touchedAccts = m.engine.TrashMessagesBatch(ctx, targets, onProgress)
			for _, acctID := range touchedAccts {
				m.syncAccountTrashFolderSilent(acctID)
			}
		}
		m.reloadFromEngine()
		m.dispatch(func() {
			m.cleanupRunning.Set(false)
			m.cleanupProgressText.Set("")
			m.cleanupSelectedIDs.Set(map[string]bool{})
			m.RefreshLocalStorageStats()
			if failed > 0 && done == 0 {
				m.flashActionState(targetStateSig, ActionError, 2200*time.Millisecond)
			} else {
				m.flashActionState(targetStateSig, ActionSuccess, 1800*time.Millisecond)
			}
			if failed > 0 {
				m.Notify(fmt.Sprintf("已清理 %d 封（%d 封失败），约释放 %s", done, failed, mail.FormatByteSize(totalBytes)))
			} else if permanent {
				m.Notify(fmt.Sprintf("已永久彻底清除 %d 封邮件，约释放 %s", done, mail.FormatByteSize(totalBytes)))
			} else {
				m.Notify(fmt.Sprintf("已将 %d 封邮件移至废纸篓，约释放 %s", done, mail.FormatByteSize(totalBytes)))
			}
		})
	}()
}

const maxCachedAISummaries = 64

type listScrollMode uint8

const (
	listScrollModeTop listScrollMode = iota
	listScrollModeCenter
	listScrollModeReveal
)

type listScrollRequest struct {
	seq      uint64
	targetID string
	mode     listScrollMode
}

// scrollListToTop 触发虚拟滚动邮件列表平滑回到顶部（切换视图/文件夹时调用）。
func (m *MailModel) scrollListToTop() {
	if m == nil || m.listScrollReq == nil {
		return
	}
	prev := m.listScrollReq.Peek()
	m.listScrollReq.Set(listScrollRequest{
		seq:  prev.seq + 1,
		mode: listScrollModeTop,
	})
}

// scrollListToMessage 触发虚拟滚动邮件列表定位到指定邮件行（用于通知跳转、往来邮件定位与键盘切换）。
func (m *MailModel) scrollListToMessage(targetID string, mode listScrollMode) {
	if m == nil || m.listScrollReq == nil {
		return
	}
	prev := m.listScrollReq.Peek()
	m.listScrollReq.Set(listScrollRequest{
		seq:      prev.seq + 1,
		targetID: strings.TrimSpace(targetID),
		mode:     mode,
	})
}

// putAISummaryCache 写入单封邮件的 AI 摘要缓存并维持有界 LRU 上限，防止长时间运行内存无限增长。
func (m *MailModel) putAISummaryCache(emailID string, res ai.SummaryResult) {
	if m == nil || emailID == "" {
		return
	}
	old := m.aiSummaries.Peek()
	next := make(map[string]ai.SummaryResult, min(len(old)+1, maxCachedAISummaries+1))
	for k, v := range old {
		next[k] = v
	}
	next[emailID] = res

	// 维护最近访问顺序（存在则移至队尾）
	order := m.aiSummaryOrder[:0]
	for _, id := range m.aiSummaryOrder {
		if id != emailID {
			if _, ok := next[id]; ok {
				order = append(order, id)
			}
		}
	}
	// 兼容测试或外部直接通过 aiSummaries.Set 写入的键
	if len(order) < len(next)-1 {
		seen := make(map[string]struct{}, len(order)+1)
		for _, id := range order {
			seen[id] = struct{}{}
		}
		seen[emailID] = struct{}{}
		for id := range next {
			if _, ok := seen[id]; !ok {
				order = append(order, id)
			}
		}
	}
	order = append(order, emailID)
	for len(order) > maxCachedAISummaries {
		evictID := order[0]
		order = order[1:]
		delete(next, evictID)
	}
	m.aiSummaryOrder = order
	m.aiSummaries.Set(next)
}

// accountsEqual 比较影响界面展示的账号配置列表（刻意忽略高频变动的 LastSyncAt，避免后台静默同步触发无效重绘）。
func accountsEqual(a, b []mail.AccountConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID ||
			x.Provider != y.Provider ||
			x.Email != y.Email ||
			x.DisplayName != y.DisplayName ||
			x.Label != y.Label ||
			x.ColorHex != y.ColorHex ||
			x.IsDefault != y.IsDefault ||
			x.IMAPHost != y.IMAPHost ||
			x.IMAPPort != y.IMAPPort ||
			x.IMAPTLS != y.IMAPTLS ||
			x.SMTPHost != y.SMTPHost ||
			x.SMTPPort != y.SMTPPort ||
			x.SMTPTLS != y.SMTPTLS ||
			x.Username != y.Username ||
			x.RequireIMAPID != y.RequireIMAPID ||
			x.LastError != y.LastError {
			return false
		}
	}
	return true
}

// autoMoveRulesEqual 判断自动分类规则列表是否完全一致，无变更时跳过信号更新。
func autoMoveRulesEqual(a, b []mail.AutoMoveRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID ||
			x.AccountID != y.AccountID ||
			x.Name != y.Name ||
			x.Enabled != y.Enabled ||
			x.MatchType != y.MatchType ||
			x.MatchValue != y.MatchValue ||
			x.MatchDisplayName != y.MatchDisplayName ||
			x.TargetFolderID != y.TargetFolderID ||
			x.TargetFolderName != y.TargetFolderName ||
			x.MatchedCount != y.MatchedCount {
			return false
		}
	}
	return true
}

// messagesEqual 快速比较两份邮件切片是否存在任意 UI 关心的状态或内容变动，
// 防止后台静默同步在 0 新邮件、0 状态变更时无谓触发响应式图谱重算与隐藏窗口 Metal 重绘。
func messagesEqual(a, b []mail.Message) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID ||
			x.RemoteID != y.RemoteID ||
			x.ThreadID != y.ThreadID ||
			x.InReplyTo != y.InReplyTo ||
			!x.SnoozedUntil.Equal(y.SnoozedUntil) ||
			x.AccountID != y.AccountID ||
			x.AccountLabel != y.AccountLabel ||
			x.AccountColorHex != y.AccountColorHex ||
			x.FromName != y.FromName ||
			x.FromEmail != y.FromEmail ||
			x.Subject != y.Subject ||
			x.Snippet != y.Snippet ||
			x.BodyTextRef != y.BodyTextRef ||
			x.BodyTextBytes != y.BodyTextBytes ||
			x.BodyHTMLRef != y.BodyHTMLRef ||
			x.BodyHTMLBytes != y.BodyHTMLBytes ||
			x.BodyTruncated != y.BodyTruncated ||
			x.BodyFullLoaded != y.BodyFullLoaded ||
			x.Unread != y.Unread ||
			x.Starred != y.Starred ||
			x.Archived != y.Archived ||
			x.Deleted != y.Deleted ||
			x.FolderRole != y.FolderRole ||
			x.HasAttach != y.HasAttach ||
			x.AvatarText != y.AvatarText ||
			!x.Date.Equal(y.Date) ||
			len(x.BodyText) != len(y.BodyText) ||
			len(x.BodyHTML) != len(y.BodyHTML) ||
			len(x.Attachments) != len(y.Attachments) ||
			!slices.Equal(x.FolderIDs, y.FolderIDs) ||
			!slices.Equal(x.References, y.References) ||
			!slices.Equal(x.To, y.To) ||
			!slices.Equal(x.Cc, y.Cc) ||
			x.BodyText != y.BodyText ||
			x.BodyHTML != y.BodyHTML {
			return false
		}
		for j := range x.Attachments {
			if x.Attachments[j] != y.Attachments[j] {
				return false
			}
		}
	}
	return true
}

// messageRowVisualEqual 比较单封邮件在列表行上展示的视觉字段，确保非视觉字段变更不触发虚拟列表行内重算。
func messageRowVisualEqual(a, b mail.Message) bool {
	return a.ID == b.ID &&
		a.AccountID == b.AccountID &&
		a.AccountLabel == b.AccountLabel &&
		a.AccountColorHex == b.AccountColorHex &&
		a.FromName == b.FromName &&
		a.FromEmail == b.FromEmail &&
		a.AvatarText == b.AvatarText &&
		a.Subject == b.Subject &&
		a.Snippet == b.Snippet &&
		a.Unread == b.Unread &&
		a.Starred == b.Starred &&
		a.HasAttach == b.HasAttach &&
		a.SnoozedUntil.Equal(b.SnoozedUntil) &&
		a.Date.Equal(b.Date)
}
