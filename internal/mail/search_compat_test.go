package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func TestSearchFieldLocalFTSAndMemory(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "search_fields.db")
	mdb, err := OpenMailDB(dbPath)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer mdb.Close()

	now := time.Now()
	msgs := []Message{
		{
			ID:        "a1:INBOX:1",
			AccountID: "a1",
			RemoteID:  "INBOX:1",
			FromName:  "林晨",
			FromEmail: "linchen@example.org",
			To:        []string{"周明 <zhouming@example.org>"},
			Subject:   "季度架构评审纪要",
			Snippet:   "摘要：讨论网关灰度切换方案",
			BodyText:  "正文详情：本周五完成核心链路压测报告",
			Attachments: []Attachment{
				{ID: "att-1", Filename: "压测指标汇总.xlsx", Size: 1024},
			},
			HasAttach:  true,
			Date:       now,
			FolderRole: RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
		{
			ID:         "a1:INBOX:2",
			AccountID:  "a1",
			RemoteID:   "INBOX:2",
			FromName:   "周明",
			FromEmail:  "zhouming@example.org",
			To:         []string{"林晨 <linchen@example.org>"},
			Cc:         []string{"韩雪 <hanxue@example.org>"},
			Subject:    "关于林晨提出的排期确认",
			Snippet:    "已确认无阻塞项",
			BodyText:   "请查看附件中的交付清单",
			Date:       now.Add(-time.Hour),
			FolderRole: RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
	}
	if err := mdb.UpsertMessages(msgs); err != nil {
		t.Fatalf("写入测试邮件失败: %v", err)
	}

	// 1. 按发件人搜索「林晨」仅应命中第 1 封（不应命中第 2 封主题/收件人里的「林晨」）
	fromIDs, err := mdb.SearchLocalIDsByField("a1", "林晨", SearchFieldFrom, 20)
	if err != nil || !slices.Equal(fromIDs, []string{"a1:INBOX:1"}) {
		t.Fatalf("发件人搜索「林晨」期望仅命中 a1:INBOX:1，实际=%v err=%v", fromIDs, err)
	}
	if !MessageMatchesSearchField(msgs[0], "林晨", SearchFieldFrom) || MessageMatchesSearchField(msgs[1], "林晨", SearchFieldFrom) {
		t.Fatal("内存按发件人匹配结果与预期不符")
	}

	// 2. 按收件人搜索「韩雪」与「林晨」分别精准命中抄送与收件人
	toIDs, err := mdb.SearchLocalIDsByField("a1", "韩雪", SearchFieldTo, 20)
	if err != nil || !slices.Equal(toIDs, []string{"a1:INBOX:2"}) {
		t.Fatalf("收件人搜索「韩雪」期望仅命中 a1:INBOX:2，实际=%v err=%v", toIDs, err)
	}
	toLinIDs, err := mdb.SearchLocalIDsByField("a1", "林晨", SearchFieldTo, 20)
	if err != nil || !slices.Equal(toLinIDs, []string{"a1:INBOX:2"}) {
		t.Fatalf("收件人搜索「林晨」期望仅命中 a1:INBOX:2，实际=%v err=%v", toLinIDs, err)
	}

	// 3. 按主题搜索「林晨」仅命中第 2 封；搜「架构评审」仅命中第 1 封
	subjIDs, err := mdb.SearchLocalIDsByField("a1", "林晨", SearchFieldSubject, 20)
	if err != nil || !slices.Equal(subjIDs, []string{"a1:INBOX:2"}) {
		t.Fatalf("主题搜索「林晨」期望仅命中 a1:INBOX:2，实际=%v err=%v", subjIDs, err)
	}
	subjLongIDs, err := mdb.SearchLocalIDsByField("a1", "架构评审", SearchFieldSubject, 20)
	if err != nil || !slices.Equal(subjLongIDs, []string{"a1:INBOX:1"}) {
		t.Fatalf("主题搜索「架构评审」期望仅命中 a1:INBOX:1，实际=%v err=%v", subjLongIDs, err)
	}

	// 4. 按正文搜索「压测报告」仅命中第 1 封，搜主题词「架构评审」不命中正文
	bodyIDs, err := mdb.SearchLocalIDsByField("a1", "压测报告", SearchFieldBody, 20)
	if err != nil || !slices.Equal(bodyIDs, []string{"a1:INBOX:1"}) {
		t.Fatalf("正文搜索「压测报告」期望仅命中 a1:INBOX:1，实际=%v err=%v", bodyIDs, err)
	}
	bodyMissIDs, err := mdb.SearchLocalIDsByField("a1", "架构评审", SearchFieldBody, 20)
	if err != nil || len(bodyMissIDs) != 0 {
		t.Fatalf("正文搜索不应命中仅存在于主题中的词，实际=%v err=%v", bodyMissIDs, err)
	}

	// 5. 按附件文件名搜索「压测指标」仅命中第 1 封
	attIDs, err := mdb.SearchLocalIDsByField("a1", "压测指标", SearchFieldAttachment, 20)
	if err != nil || !slices.Equal(attIDs, []string{"a1:INBOX:1"}) {
		t.Fatalf("附件搜索「压测指标」期望仅命中 a1:INBOX:1，实际=%v err=%v", attIDs, err)
	}
}

func TestPickSearchFoldersCoversCustomAndPreservesGmailAllMail(t *testing.T) {
	imapFolders := []Folder{
		{ID: "INBOX", Role: RoleInbox},
		{ID: "已发送", Role: RoleSent},
		{ID: "草稿箱", Role: RoleDrafts},
		{ID: "已删除", Role: RoleTrash},
		{ID: "垃圾邮件", Role: RoleSpam},
		{ID: "项目组", Role: RoleCustom},
		{ID: "归档资料", Role: RoleCustom},
		{ID: "[Gmail]", Role: RoleCustom},
	}
	got := pickSearchFolders(ProviderIMAP, imapFolders)
	want := []string{"INBOX", "已发送", "项目组", "归档资料"}
	if !slices.Equal(got, want) {
		t.Fatalf("常规 IMAP 全局搜索目录应按优先级覆盖主目录与自定义目录并排除垃圾/废纸篓/草稿箱，want=%v got=%v", want, got)
	}

	gmailFolders := []Folder{
		{ID: "INBOX", Role: RoleInbox},
		{ID: "[Gmail]", Role: RoleCustom},
		{ID: "[Google Mail]", Role: RoleCustom},
		{ID: "[Gmail]/All Mail", Role: RoleArchive},
		{ID: "Work", Role: RoleCustom},
	}
	gotGmail := pickSearchFolders(ProviderGmail, gmailFolders)
	if !slices.Equal(gotGmail, []string{"[Gmail]/All Mail"}) {
		t.Fatalf("Gmail 存在 All Mail 时应继续仅查 All Mail 避免重复检索，got=%v", gotGmail)
	}
	if !IsNonSelectableContainerMailbox("[Gmail]") || !IsNonSelectableContainerMailbox("[Google Mail]/") || IsNonSelectableContainerMailbox("[Gmail]/All Mail") {
		t.Fatalf("Gmail 虚拟父容器识别逻辑不符合预期")
	}
}

func TestResolveSearchAltQueriesFromCacheAndContacts(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "alt_queries.db")
	mdb, err := OpenMailDB(dbPath)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer mdb.Close()

	_, err = mdb.UpsertManualContact(Contact{
		Email:       "chenwei@example.org",
		DisplayName: "陈伟",
		Source:      ContactSourceManual,
	}, "")
	if err != nil {
		t.Fatalf("写入联系人失败: %v", err)
	}

	eng := &Engine{
		db: mdb,
		messages: map[string][]Message{
			"acct-1": {
				{
					ID:        "m1",
					AccountID: "acct-1",
					FromName:  "陈伟（研发）",
					FromEmail: "cw-dev@example.org",
				},
			},
		},
	}
	alts := eng.resolveSearchAltQueries("acct-1", "陈伟", SearchFieldFrom)
	if !slices.Contains(alts, "cw-dev@example.org") || !slices.Contains(alts, "chenwei@example.org") {
		t.Fatalf("中文姓名应从缓存邮件与通讯录反查出对应 ASCII 邮箱地址，实际=%v", alts)
	}
	// 主题搜索不应反查发件人邮箱地址
	if subjAlts := eng.resolveSearchAltQueries("acct-1", "陈伟", SearchFieldSubject); len(subjAlts) != 0 {
		t.Fatalf("主题搜索不应附带联系人邮箱反查，实际=%v", subjAlts)
	}
	// 纯 ASCII 词无需反查
	if asciiAlts := eng.resolveSearchAltQueries("acct-1", "chenwei", SearchFieldFrom); len(asciiAlts) != 0 {
		t.Fatalf("纯 ASCII 搜索词无需反查，实际=%v", asciiAlts)
	}
}

type mockSearchMsg struct {
	seq       uint32
	fromName  string
	fromLocal string
	fromHost  string
	subject   string
}

type mockIMAPSearchServer struct {
	mu           sync.Mutex
	caps         string
	msgs         []mockSearchMsg
	bogusAllSeqs bool
	emptyUTF8    bool
	searchCmds   []string
	envFetchCnt  int
}

func startMockIMAPSearchClient(t *testing.T, srv *mockIMAPSearchServer) (*imapclient.Client, net.Conn, func()) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer serverConn.Close()
		r := bufio.NewReader(serverConn)
		w := bufio.NewWriter(serverConn)
		_, _ = fmt.Fprintf(w, "* OK [CAPABILITY %s] Mock IMAP ready\r\n", srv.caps)
		_ = w.Flush()

		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			// 处理同步字面量 {N}
			for strings.HasSuffix(line, "}") {
				open := strings.LastIndexByte(line, '{')
				if open < 0 {
					break
				}
				sizeStr := strings.TrimSuffix(line[open+1:len(line)-1], "+")
				n, perr := strconv.Atoi(sizeStr)
				if perr != nil || n < 0 {
					break
				}
				if !strings.HasSuffix(line, "+}") {
					_, _ = fmt.Fprintf(w, "+ Ready for literal data\r\n")
					_ = w.Flush()
				}
				lit := make([]byte, n)
				for off := 0; off < n; {
					k, rerr := r.Read(lit[off:])
					if rerr != nil {
						return
					}
					off += k
				}
				restLine, rerr := r.ReadString('\n')
				if rerr != nil {
					return
				}
				line = line[:open] + string(lit) + strings.TrimRight(restLine, "\r\n")
			}

			parts := strings.SplitN(line, " ", 2)
			if len(parts) < 2 {
				continue
			}
			tag, rest := parts[0], parts[1]
			upper := strings.ToUpper(rest)

			switch {
			case strings.HasPrefix(upper, "CAPABILITY"):
				_, _ = fmt.Fprintf(w, "* CAPABILITY %s\r\n%s OK CAPABILITY completed\r\n", srv.caps, tag)
			case strings.HasPrefix(upper, "SEARCH "):
				srv.mu.Lock()
				srv.searchCmds = append(srv.searchCmds, rest)
				bogus := srv.bogusAllSeqs
				emptyUTF8 := srv.emptyUTF8
				total := len(srv.msgs)
				srv.mu.Unlock()

				if bogus {
					nums := make([]string, total)
					for i := 0; i < total; i++ {
						nums[i] = strconv.Itoa(i + 1)
					}
					_, _ = fmt.Fprintf(w, "* SEARCH %s\r\n%s OK SEARCH completed\r\n", strings.Join(nums, " "), tag)
				} else if emptyUTF8 && strings.Contains(upper, "CHARSET UTF-8") {
					_, _ = fmt.Fprintf(w, "* SEARCH\r\n%s OK SEARCH completed\r\n", tag)
				} else {
					_, _ = fmt.Fprintf(w, "* SEARCH\r\n%s OK SEARCH completed\r\n", tag)
				}
			case strings.HasPrefix(upper, "FETCH "):
				srv.mu.Lock()
				srv.envFetchCnt++
				msgs := srv.msgs
				srv.mu.Unlock()

				fields := strings.Fields(rest)
				seqs := parseMockSeqRange(fields[1], uint32(len(msgs)))
				for _, seq := range seqs {
					m := msgs[seq-1]
					encFrom := mime.BEncoding.Encode("UTF-8", m.fromName)
					encSubj := mime.BEncoding.Encode("UTF-8", m.subject)
					_, _ = fmt.Fprintf(w,
						`* %d FETCH (UID %d ENVELOPE ("Mon, 01 Dec 2026 10:00:00 +0800" "%s" (("%s" NIL "%s" "%s")) NIL NIL NIL NIL NIL NIL "<m%d@example.org>"))`+"\r\n",
						seq, seq+1000, encSubj, encFrom, m.fromLocal, m.fromHost, seq,
					)
				}
				_, _ = fmt.Fprintf(w, "%s OK FETCH completed\r\n", tag)
			case strings.HasPrefix(upper, "LOGOUT"):
				_, _ = fmt.Fprintf(w, "* BYE\r\n%s OK LOGOUT\r\n", tag)
				_ = w.Flush()
				return
			default:
				_, _ = fmt.Fprintf(w, "%s OK done\r\n", tag)
			}
			_ = w.Flush()
		}
	}()

	c := imapclient.New(clientConn, nil)
	if err := c.WaitGreeting(); err != nil {
		t.Fatalf("等待 IMAP greeting 失败: %v", err)
	}
	cleanup := func() {
		_ = c.Close()
		<-done
	}
	return c, clientConn, cleanup
}

func parseMockSeqRange(expr string, maxSeq uint32) []uint32 {
	var out []uint32
	for _, seg := range strings.Split(expr, ",") {
		if strings.Contains(seg, ":") {
			ab := strings.SplitN(seg, ":", 2)
			lo, _ := strconv.Atoi(ab[0])
			hi, _ := strconv.Atoi(ab[1])
			if lo > hi {
				lo, hi = hi, lo
			}
			for i := lo; i <= hi; i++ {
				if i >= 1 && uint32(i) <= maxSeq {
					out = append(out, uint32(i))
				}
			}
		} else {
			n, _ := strconv.Atoi(seg)
			if n >= 1 && uint32(n) <= maxSeq {
				out = append(out, uint32(n))
			}
		}
	}
	return out
}

func TestIMAPSearchBogusFullMailboxAndNonASCIIEnvelopeFallback(t *testing.T) {
	// 构造 25 封邮件，仅第 7 封来自「张明」，其余均为无关邮件
	msgs := make([]mockSearchMsg, 25)
	for i := range msgs {
		msgs[i] = mockSearchMsg{
			seq:       uint32(i + 1),
			fromName:  fmt.Sprintf("同事%d", i+1),
			fromLocal: fmt.Sprintf("user%d", i+1),
			fromHost:  "example.org",
			subject:   fmt.Sprintf("常规通告 #%d", i+1),
		}
	}
	msgs[6] = mockSearchMsg{
		seq:       7,
		fromName:  "张明",
		fromLocal: "zhangming",
		fromHost:  "example.org",
		subject:   "测试方案确认",
	}

	// 场景 1：老旧非标准 IMAP 服务器对 SEARCH 异常吐出整箱 25 封序号
	t.Run("detects_bogus_full_mailbox_and_falls_back_to_envelope", func(t *testing.T) {
		srv := &mockIMAPSearchServer{
			caps:         "IMAP4rev1",
			msgs:         msgs,
			bogusAllSeqs: true,
		}
		c, conn, cleanup := startMockIMAPSearchClient(t, srv)
		defer cleanup()

		nums, broken := searchMailboxByFieldLocked(context.Background(), c, conn, "me@example.org", "INBOX", 25, "zhangming", SearchFieldAll, nil)
		if !broken || len(nums) != 0 {
			t.Fatalf("异常吐全箱响应应被识别并丢弃脏序号，got nums=%v broken=%v", nums, broken)
		}
		for _, cmd := range srv.searchCmds {
			if strings.Contains(strings.ToUpper(cmd), " OR ") {
				t.Fatalf("单键搜索绝不应发送嵌套 OR 语句，实际命令=%q", cmd)
			}
		}

		// 随后走轻量 ENVELOPE 兜底扫描，应精准命中第 7 封
		var hits []uint32
		err := scanMailboxEnvelopesLocked(context.Background(), c, conn, 25, 100, "zhangming", SearchFieldAll, nil, map[uint32]bool{}, func(seqHits []uint32) (bool, error) {
			hits = append(hits, seqHits...)
			return false, nil
		})
		if err != nil {
			t.Fatalf("信封兜底扫描失败: %v", err)
		}
		if !slices.Equal(hits, []uint32{7}) {
			t.Fatalf("信封兜底扫描应精准命中 seq=7，实际=%v", hits)
		}
	})

	// 场景 2：老旧非标准 IMAP4rev1 中文 SEARCH 返回 0 命中时，信封兜底能解码 RFC 2047 精准命中；
	// 而现代标准 IMAP（具备 ESEARCH / UTF8=ACCEPT）则判定 supportsReliableUTF8Search == true，避免多余信封扫描。
	t.Run("non_ascii_fallback_only_for_legacy_imap", func(t *testing.T) {
		legacySrv := &mockIMAPSearchServer{
			caps:      "IMAP4rev1",
			msgs:      msgs,
			emptyUTF8: true,
		}
		cLegacy, connLegacy, cleanLegacy := startMockIMAPSearchClient(t, legacySrv)
		defer cleanLegacy()

		if supportsReliableUTF8Search(ProviderIMAP, cLegacy.Caps()) {
			t.Fatal("仅支持 IMAP4rev1 的老旧服务器不应被视为具备可靠 UTF-8 搜索能力")
		}
		var zhHits []uint32
		err := scanMailboxEnvelopesLocked(context.Background(), cLegacy, connLegacy, 25, 100, "张明", SearchFieldFrom, nil, map[uint32]bool{}, func(seqHits []uint32) (bool, error) {
			zhHits = append(zhHits, seqHits...)
			return false, nil
		})
		if err != nil || !slices.Equal(zhHits, []uint32{7}) {
			t.Fatalf("老旧 IMAP 中文发件人信封兜底应精准命中 seq=7，实际=%v err=%v", zhHits, err)
		}

		modernCaps := imap.CapSet{
			imap.CapIMAP4rev1: {},
			imap.CapESearch:   {},
		}
		if !supportsReliableUTF8Search(ProviderIMAP, modernCaps) {
			t.Fatal("支持 ESEARCH 的标准现代 IMAP 服务器应直走原生搜索，避免冗余信封扫描")
		}
		if !supportsReliableUTF8Search(ProviderGmail, nil) || !supportsReliableUTF8Search(ProviderICloud, nil) {
			t.Fatal("Gmail / iCloud 等标准邮箱应直走原生 UTF-8 搜索")
		}
	})
}

func TestSearchTruncatedAttachmentAndTargetedTextPartVerification(t *testing.T) {
	// 1. 构造带大附件邮件：Part 1 (multipart/alternative) 的 1.1 text/plain 与 1.2 text/html 均在前 64 KiB 内完整结束，
	//    Part 2 为 1.3 MB Word 附件，在 64 KiB 处截断。
	var rawBuf strings.Builder
	rawBuf.WriteString("From: =?UTF-8?B?6ZmG56eR?= <ops@example.org>\r\n")
	rawBuf.WriteString("Subject: =?UTF-8?B?5Zub5bedNUfovajkuqTlubPlj7Dpg6jnvbI=?=\r\n")
	rawBuf.WriteString("MIME-Version: 1.0\r\n")
	rawBuf.WriteString("Content-Type: multipart/mixed; boundary=\"MIXED\"\r\n\r\n")
	rawBuf.WriteString("--MIXED\r\n")
	rawBuf.WriteString("Content-Type: multipart/alternative; boundary=\"ALT\"\r\n\r\n")
	rawBuf.WriteString("--ALT\r\n")
	rawBuf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
	rawBuf.WriteString("各位领导、同事好：已完成平台部署工作，请进一步推进交付，谢谢。\r\n")
	rawBuf.WriteString("--ALT\r\n")
	rawBuf.WriteString("Content-Type: text/html; charset=UTF-8\r\n\r\n")
	rawBuf.WriteString("<p>各位领导、同事好：已完成平台部署工作，请进一步推进交付，谢谢。</p>\r\n")
	rawBuf.WriteString("--ALT--\r\n")
	rawBuf.WriteString("--MIXED\r\n")
	rawBuf.WriteString("Content-Type: application/msword; name=\"deploy.doc\"\r\n")
	rawBuf.WriteString("Content-Disposition: attachment; filename=\"deploy.doc\"\r\n")
	rawBuf.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	rawBuf.WriteString(strings.Repeat("QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFB\r\n", 2000))
	truncatedRaw := []byte(rawBuf.String()[:imapSearchPartialBodyBytes])

	parsed := ParseMIMEBody(truncatedRaw)
	if !parsed.CompleteTextSections["1.1"] || !parsed.CompleteTextSections["1.2"] {
		t.Fatalf("附件前的完整文本分段应被识别为 CompleteTextSections，实际=%v", parsed.CompleteTextSections)
	}

	bsWithAttachment := &imap.BodyStructureMultiPart{
		Subtype: "mixed",
		Children: []imap.BodyStructure{
			&imap.BodyStructureMultiPart{
				Subtype: "alternative",
				Children: []imap.BodyStructure{
					&imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Params: map[string]string{"charset": "UTF-8"}, Size: 120},
					&imap.BodyStructureSinglePart{Type: "text", Subtype: "html", Params: map[string]string{"charset": "UTF-8"}, Size: 160},
				},
			},
			&imap.BodyStructureSinglePart{
				Type:     "application",
				Subtype:  "msword",
				Encoding: "base64",
				Size:     1300000,
				Extended: &imap.BodyStructureSinglePartExt{
					Disposition: &imap.BodyStructureDisposition{Value: "attachment", Params: map[string]string{"filename": "deploy.doc"}},
				},
			},
		},
	}

	if missing := missingBodyTextParts(bsWithAttachment, parsed.CompleteTextSections); len(missing) != 0 {
		t.Fatalf("所有文本分段已在前 64 KiB 完整解出时，不应有缺失文本分段，实际=%+v", missing)
	}
	msgUnrelated := Message{
		Subject:       "四川5G轨交企业平台项目完成部署",
		Snippet:       BuildSnippet("", parsed.Text, parsed.HTML),
		BodyText:      parsed.Text,
		BodyHTML:      parsed.HTML,
		BodyTruncated: true,
	}
	if verifyFetchedSearchMatch(msgUnrelated, "搬家", SearchFieldAll, nil) {
		t.Fatal("带大附件但正文不含关键词的邮件绝不应通过本地搜索核验")
	}
	if verifyFetchedSearchMatch(msgUnrelated, "搬家", SearchFieldBody, nil) {
		t.Fatal("正文模式下带大附件但正文不含关键词的邮件绝不应通过本地搜索核验")
	}
	// 零网络请求验证：即使 c 为 nil，因为缺失分段为空，fetchAndVerifyTruncatedBodyLocked 应直接返回 false 而不会触发网络请求
	if fetchAndVerifyTruncatedBodyLocked(context.Background(), nil, nil, 1, bsWithAttachment, parsed.CompleteTextSections, &msgUnrelated, "搬家", SearchFieldBody, nil) {
		t.Fatal("文本分段完整的带附件无关邮件应零流量直接淘汰")
	}

	// 2. 场景：前 64 KiB 被内嵌大图占满，真正包含「搬家」的 text/plain 位于 Part 2（Base64 编码），
	//    fetchAndVerifyTruncatedBodyLocked 应只拉取 Part 2 解码核验并精准命中。
	hitPartB64 := base64.StdEncoding.EncodeToString([]byte("通知：下周五安排部门整体搬家，请提前打包个人物品。"))
	missPartB64 := base64.StdEncoding.EncodeToString([]byte("通知：下周五安排常规设备巡检，请提前做好记录。"))

	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})
	var fetchedCmds []string
	var cmdMu sync.Mutex
	go func() {
		defer close(done)
		defer serverConn.Close()
		r := bufio.NewReader(serverConn)
		w := bufio.NewWriter(serverConn)
		_, _ = fmt.Fprintf(w, "* OK [CAPABILITY IMAP4rev1] Mock Ready\r\n")
		_ = w.Flush()
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			parts := strings.SplitN(line, " ", 2)
			if len(parts) < 2 {
				continue
			}
			tag, rest := parts[0], parts[1]
			upper := strings.ToUpper(rest)
			if strings.HasPrefix(upper, "FETCH ") {
				cmdMu.Lock()
				fetchedCmds = append(fetchedCmds, rest)
				cmdMu.Unlock()
				fields := strings.Fields(rest)
				seq, _ := strconv.Atoi(fields[1])
				payload := missPartB64
				if seq == 1 {
					payload = hitPartB64
				}
				_, _ = fmt.Fprintf(w, "* %d FETCH (BODY[2] {%d}\r\n%s)\r\n%s OK FETCH completed\r\n", seq, len(payload), payload, tag)
			} else if strings.HasPrefix(upper, "LOGOUT") {
				_, _ = fmt.Fprintf(w, "* BYE\r\n%s OK LOGOUT\r\n", tag)
				_ = w.Flush()
				return
			} else {
				_, _ = fmt.Fprintf(w, "%s OK done\r\n", tag)
			}
			_ = w.Flush()
		}
	}()
	c := imapclient.New(clientConn, nil)
	if err := c.WaitGreeting(); err != nil {
		t.Fatalf("等待 greeting 失败: %v", err)
	}
	defer func() {
		_ = c.Close()
		<-done
	}()

	bsImageBeforeText := &imap.BodyStructureMultiPart{
		Subtype: "mixed",
		Children: []imap.BodyStructure{
			&imap.BodyStructureSinglePart{Type: "image", Subtype: "png", Encoding: "base64", Size: 200000},
			&imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Encoding: "base64", Params: map[string]string{"charset": "UTF-8"}, Size: uint32(len(hitPartB64))},
		},
	}

	msgHit := Message{Subject: "下周安排", BodyTruncated: true}
	if !fetchAndVerifyTruncatedBodyLocked(context.Background(), c, clientConn, 1, bsImageBeforeText, nil, &msgHit, "搬家", SearchFieldBody, nil) {
		t.Fatal("落在 64 KiB 之后且真包含「搬家」的文本分段应定向拉取核验命中")
	}
	if !strings.Contains(msgHit.BodyText, "搬家") || !strings.Contains(msgHit.Snippet, "搬家") {
		t.Fatalf("命中后应补齐正文与摘要以便高亮展示，BodyText=%q Snippet=%q", msgHit.BodyText, msgHit.Snippet)
	}

	msgMiss := Message{Subject: "下周安排", BodyTruncated: true}
	if fetchAndVerifyTruncatedBodyLocked(context.Background(), c, clientConn, 2, bsImageBeforeText, nil, &msgMiss, "搬家", SearchFieldBody, nil) {
		t.Fatal("落在 64 KiB 之后但不包含「搬家」的文本分段核验后应被淘汰")
	}

	cmdMu.Lock()
	defer cmdMu.Unlock()
	if len(fetchedCmds) != 2 ||
		!strings.Contains(strings.ToUpper(fetchedCmds[0]), "BODY.PEEK[2]") ||
		strings.Contains(fetchedCmds[0], "<0.") {
		t.Fatalf("常规大小文本分段应发送标准 BODY.PEEK[2]（不附带部分偏移）并跳过图片/附件，实际命令=%v", fetchedCmds)
	}
}

func TestIMAPSearchShortQueryBogusFullMailboxBodyDropped(t *testing.T) {
	// 模拟企业邮对 2 字中文「搬家」的 SEARCH TEXT/BODY 异常返回全箱 25 封无关邮件，
	// 抽样最新 3 封严格核验 0 命中后应立即判定 bogus 并丢弃。
	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})
	const total = 25

	var sampleBody strings.Builder
	sampleBody.WriteString("From: ops@example.org\r\n")
	sampleBody.WriteString("Subject: Routine Notice\r\n")
	sampleBody.WriteString("MIME-Version: 1.0\r\n")
	sampleBody.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
	sampleBody.WriteString("常规系统部署通知，已完成验证。")
	sampleRaw := sampleBody.String()

	go func() {
		defer close(done)
		defer serverConn.Close()
		r := bufio.NewReader(serverConn)
		w := bufio.NewWriter(serverConn)
		_, _ = fmt.Fprintf(w, "* OK [CAPABILITY IMAP4rev1] Mock Ready\r\n")
		_ = w.Flush()
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			for strings.HasSuffix(line, "}") {
				open := strings.LastIndexByte(line, '{')
				if open < 0 {
					break
				}
				sizeStr := strings.TrimSuffix(line[open+1:len(line)-1], "+")
				n, perr := strconv.Atoi(sizeStr)
				if perr != nil || n < 0 {
					break
				}
				if !strings.HasSuffix(line, "+}") {
					_, _ = fmt.Fprintf(w, "+ Ready\r\n")
					_ = w.Flush()
				}
				lit := make([]byte, n)
				for off := 0; off < n; {
					k, rerr := r.Read(lit[off:])
					if rerr != nil {
						return
					}
					off += k
				}
				restLine, rerr := r.ReadString('\n')
				if rerr != nil {
					return
				}
				line = line[:open] + string(lit) + strings.TrimRight(restLine, "\r\n")
			}
			parts := strings.SplitN(line, " ", 2)
			if len(parts) < 2 {
				continue
			}
			tag, rest := parts[0], parts[1]
			upper := strings.ToUpper(rest)
			switch {
			case strings.HasPrefix(upper, "SEARCH "):
				nums := make([]string, total)
				for i := 0; i < total; i++ {
					nums[i] = strconv.Itoa(i + 1)
				}
				_, _ = fmt.Fprintf(w, "* SEARCH %s\r\n%s OK SEARCH completed\r\n", strings.Join(nums, " "), tag)
			case strings.HasPrefix(upper, "FETCH "):
				fields := strings.Fields(rest)
				seqs := parseMockSeqRange(fields[1], total)
				for _, seq := range seqs {
					_, _ = fmt.Fprintf(w,
						`* %d FETCH (UID %d RFC822.SIZE %d ENVELOPE ("Mon, 01 Dec 2026 10:00:00 +0800" "Routine Notice" (("Ops" NIL "ops" "example.org")) NIL NIL NIL NIL NIL NIL "<m%d@example.org>") BODY[]<0> {%d}`+"\r\n%s)\r\n",
						seq, seq+1000, len(sampleRaw), seq, len(sampleRaw), sampleRaw,
					)
				}
				_, _ = fmt.Fprintf(w, "%s OK FETCH completed\r\n", tag)
			case strings.HasPrefix(upper, "LOGOUT"):
				_, _ = fmt.Fprintf(w, "* BYE\r\n%s OK LOGOUT\r\n", tag)
				_ = w.Flush()
				return
			default:
				_, _ = fmt.Fprintf(w, "%s OK done\r\n", tag)
			}
			_ = w.Flush()
		}
	}()

	c := imapclient.New(clientConn, nil)
	if err := c.WaitGreeting(); err != nil {
		t.Fatalf("等待 greeting 失败: %v", err)
	}
	defer func() {
		_ = c.Close()
		<-done
	}()

	nums, bogus := searchMailboxBodyLocked(context.Background(), c, clientConn, "me@example.org", "INBOX", total, "搬家", SearchFieldBody)
	if !bogus || len(nums) != 0 {
		t.Fatalf("2 字中文短词全箱异常响应抽样 0 命中后应判定 bogus 并丢弃，got nums=%v bogus=%v", nums, bogus)
	}
}

func TestSearchMultiTokenANDConsistency(t *testing.T) {
	msg := Message{
		FromName:  "蒋艳",
		FromEmail: "jiangyan@example.org",
		Subject:   "开放平台部D2A搬家计划方案",
		BodyText:  "第一批次安排在周五完成搬迁与工位布置。",
		BodyHTML:  "<div>第一批次安排在周五完成搬迁与工位布置，补充说明：门禁卡同步更新。</div>",
		Attachments: []Attachment{
			{ID: "a1", Filename: "D2A搬家楼层分布方案.xlsx", Size: 4096},
		},
	}
	if !MessageMatchesSearchField(msg, "搬家 方案", SearchFieldSubject) {
		t.Fatal("多词主题搜索应按 AND 精准命中「开放平台部D2A搬家计划方案」")
	}
	if MessageMatchesSearchField(msg, "搬家 预算", SearchFieldSubject) {
		t.Fatal("多词主题搜索缺少任一词时不应命中")
	}
	if !MessageMatchesSearchField(msg, "门禁卡 布置", SearchFieldBody) {
		t.Fatal("正文搜索应同时覆盖仅存在于 HTML 正文中的词并按 AND 命中")
	}
	if !MessageMatchesSearchField(msg, "D2A 方案", SearchFieldAttachment) {
		t.Fatal("多词附件名搜索应按 AND 精准命中")
	}
}
