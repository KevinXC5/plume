package ui

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

func TestBuildComposeEditorHTML(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dark      bool
		smartisan bool
		initHTML  string
		initPlain string
	}{
		{"浅色初始纯文本", false, false, "", "你好，请核对表格"},
		{"深色经典带HTML", true, false, "<table><tr><td>A</td></tr></table>", ""},
		{"深色拟物空正文", true, true, "", ""},
	} {
		doc := buildComposeEditorHTML(42, tc.initHTML, tc.initPlain, tc.dark, tc.smartisan)
		for _, bad := range []string{"__CSP__", "__NONCE__", "__SESSION__", "__DARK__", "__SMARTISAN__", "__INIT_HTML__"} {
			if strings.Contains(doc, bad) {
				t.Fatalf("[%s] 编辑器模板存在未替换占位符 %s", tc.name, bad)
			}
		}
		for _, want := range []string{
			`contenteditable="true"`,
			"window.__plumeEditor",
			"sanitizePastedHTML",
			"normalizePastedHTML",
			"inlineDocumentStyles",
			"tryPlainTSVToTableHTML",
			"compressImageFile",
			"plumeCompose.Sync",
			"plumeCompose.Submit",
			"applyMention",
		} {
			if !strings.Contains(doc, want) {
				t.Fatalf("[%s] 编辑器文档缺少关键能力 %q", tc.name, want)
			}
		}
	}
}

func TestComposeRichTableAndScreenshotSend(t *testing.T) {
	m := NewMailModel(nil, true)
	m.OpenCompose("peer@example.com", "回复：放行策略表格", "")
	m.composeSigEnabled.Set(false)
	m.composeSigText.Set("")
	m.composeIncludeQuote.Set(false)

	pngB64 := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	if _, err := base64.StdEncoding.DecodeString(pngB64); err != nil {
		t.Fatal(err)
	}
	richHTML := `<table style="border-collapse:collapse;"><tr><th style="border:1px solid #D1D5DB;">项目名称</th><th style="border:1px solid #D1D5DB;">目的端口</th></tr><tr><td style="border:1px solid #D1D5DB;">天工网工业PON测评</td><td style="border:1px solid #D1D5DB;">443/830</td></tr></table><div><img src="data:image/png;base64,` + pngB64 + `"></div>`
	m.composeBodyHTML.Set(richHTML)
	// 即使未同步纯文本（例如只粘贴了表格与截图），发信时也应自动提取纯文本兜底并保留完整富文本 HTML
	m.composeBody.Set("")

	m.SendComposedEmail(false)
	msgs := m.messages.Peek()
	var sent *mail.Message
	for i := range msgs {
		if msgs[i].Subject == "回复：放行策略表格" && msgs[i].FolderRole == mail.RoleSent {
			sent = &msgs[i]
			break
		}
	}
	if sent == nil {
		t.Fatal("应成功生成已发送邮件记录")
	}
	if !strings.Contains(sent.BodyHTML, "<table") || !strings.Contains(sent.BodyHTML, "天工网工业PON测评") || !strings.Contains(sent.BodyHTML, "data:image/png;base64,") {
		t.Fatalf("已发送邮件应完整保留粘贴的表格与截图 HTML，实际=%q", sent.BodyHTML)
	}
	if !strings.Contains(sent.BodyText, "项目名称\t目的端口") {
		t.Fatalf("已发送邮件纯文本兜底应保留表格制表符结构，实际=%q", sent.BodyText)
	}
}

func TestComposeEditorLifecycleToolbarAndMentions(t *testing.T) {
	m := NewMailModel(nil, true)
	m.composeEditorCapable = true

	var (
		openedCount   int
		releasedCount int
		themeChanges  int
		execCmds      []string
		appliedMent   string
		snapReadCount int
	)
	m.onOpenComposeEditor = func(initialHTML, initialPlain string, dark, smartisan bool) {
		openedCount++
	}
	m.onReleaseComposeEditor = func() {
		releasedCount++
		m.composeEditorView.Set(nil)
	}
	m.onSetComposeEditorTheme = func(dark, smartisan bool) {
		themeChanges++
	}
	m.onExecComposeEditorCmd = func(cmd, value string) {
		execCmds = append(execCmds, cmd)
	}
	m.onApplyComposeEditorMention = func(mention string) {
		appliedMent = mention
	}
	m.onReadComposeEditorSnapshot = func(ctx context.Context) (string, string, bool) {
		snapReadCount++
		return "<b>已确认</b>", "已确认", true
	}

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 1. 打开写信弹窗应按需创建富文本编辑器
	m.OpenCompose("", "富文本联调", "")
	tt.Advance(150 * time.Millisecond)
	if openedCount != 1 {
		t.Fatalf("打开写信弹窗应触发创建编辑器 1 次，实际=%d", openedCount)
	}

	// 2. 切换深色模式只应无缝换肤，不应重建重载编辑器
	m.ToggleDarkMode()
	tt.Advance(150 * time.Millisecond)
	if openedCount != 1 || themeChanges == 0 {
		t.Fatalf("切换主题应仅触发换肤而非重载: opened=%d themeChanges=%d", openedCount, themeChanges)
	}

	// 3. 工具栏命令应直达富文本编辑器
	m.ExecComposeFormat("bold", "**加粗**")
	m.ExecComposeFormat("table", "")
	if len(execCmds) != 2 || execCmds[0] != "bold" || execCmds[1] != "table" {
		t.Fatalf("工具栏应向富文本编辑器派发 bold/table 命令，实际=%v", execCmds)
	}

	// 4. @联系人补全应由 composeMentionContext 驱动，点击后精准替换并自动填入收件人
	contacts := m.knownContacts.Peek()
	if len(contacts) == 0 {
		t.Fatal("演示模式应包含已知联系人")
	}
	target := contacts[0]
	m.composeMentionContext.Set("请 @" + string([]rune(target.Name)[:1]))
	tt.Advance(150 * time.Millisecond)
	sugs := m.SuggestBodyMentionContacts(m.composeMentionContext.Peek())
	if len(sugs) == 0 {
		t.Fatalf("输入 @ 前缀应匹配联系人候选，目标=%+v", target)
	}
	m.ApplyBodyMention(target)
	if appliedMent != "@"+target.Name {
		t.Fatalf("ApplyBodyMention 应调用富文本编辑器精确替换，实际=%q", appliedMent)
	}
	if !strings.Contains(m.composeTo.Peek(), target.Email) {
		t.Fatalf("提及联系人后应自动填入收件人，实际=%q", m.composeTo.Peek())
	}

	// 5. 关闭写信弹窗应立即销毁富文本编辑器释放内存
	m.composeOpen.Set(false)
	tt.Advance(150 * time.Millisecond)
	if releasedCount == 0 || m.composeEditorView.Peek() != nil {
		t.Fatalf("关闭写信弹窗后应立即销毁富文本编辑器，released=%d view=%v", releasedCount, m.composeEditorView.Peek())
	}
	_ = snapReadCount

	assertZeroSignalViolations(t, tt)
}
