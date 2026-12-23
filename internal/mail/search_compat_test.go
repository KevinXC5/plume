package mail

import (
	"bufio"
	"context"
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
