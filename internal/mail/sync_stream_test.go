package mail

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

func TestStreamAttachmentRoundTrip(t *testing.T) {
	path := t.TempDir() + "/data.bin"
	data := bytes.Repeat([]byte{0, 1, 2, 3, 4, 5, 255}, 12001)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	req := SendRequest{To: []string{"b@example.com"}, Attachments: []OutgoingAttachment{{Path: path, MIMEType: "application/octet-stream"}}}
	var out bytes.Buffer
	if err := WriteRFC2822Message(&out, "测试", "a@example.com", req); err != nil {
		t.Fatal(err)
	}
	got, ok, err := extractMIMEAttachment(out.Bytes(), "part-2")
	if err != nil || !ok || !bytes.Equal(got, data) {
		t.Fatalf("附件跨缓冲区往返失败 %d %v", len(got), err)
	}
	if err := WriteRFC2822Message(failedSink{}, "测试", "a@example.com", req); err == nil {
		t.Fatal("未返回写入错误")
	}
}

type failedSink struct{}

func (failedSink) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func BenchmarkOutgoingAttachment(b *testing.B) {
	for _, mb := range []int{10, 25} {
		path := b.TempDir() + "/a.bin"
		if err := os.WriteFile(path, make([]byte, mb<<20), 0600); err != nil {
			b.Fatal(err)
		}
		req := SendRequest{To: []string{"b@example.com"}, Attachments: []OutgoingAttachment{{Path: path, MIMEType: "application/octet-stream"}}}
		b.Run(fmt.Sprintf("%dMiB", mb), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := WriteRFC2822Message(io.Discard, "测试", "a@example.com", req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// 模拟每页首批 4 封、随后每批 8 封的冷启动同步。
func runFullFolder(tb testing.TB, total int) int {
	tb.Helper()
	st, err := store.New(tb.TempDir())
	if err != nil {
		tb.Fatal(err)
	}
	e, err := NewEngine(st)
	if err != nil {
		tb.Fatal(err)
	}
	defer e.Close()
	a := AccountConfig{ID: "sync", Provider: ProviderIMAP, Email: "a@example.com"}
	e.SetProviderForTest(a, &incrementalStubProvider{syncFn: func(ctx context.Context, o SyncOptions) (*SyncResult, error) {
		end := total
		if o.BeforeSeq > 0 {
			end = int(o.BeforeSeq) - 1
		}
		start := max(1, end-o.MaxResults+1)
		msgs := make([]Message, 0, end-start+1)
		for n := end; n >= start; n-- {
			rid := fmt.Sprintf("Archive\x00%d", n)
			msgs = append(msgs, Message{ID: a.ID + ":" + rid, RemoteID: rid, FolderIDs: []string{"Archive"}, FolderRole: RoleArchive, AccountID: a.ID, Date: time.Unix(int64(n), 0)})
		}
		for i, size := 0, 4; i < len(msgs); i, size = i+size, 8 {
			if o.OnBatch != nil {
				o.OnBatch(msgs[i:min(i+size, len(msgs))])
			}
		}
		return &SyncResult{Messages: msgs, TotalMessages: uint32(total), OldestSeq: uint32(start), HasMore: start > 1, SyncedAt: time.Now()}, nil
	}})
	calls := 0
	_, err = e.SyncFolderAll(context.Background(), a.ID, "Archive", nil, func() { calls++; _ = e.AllMessages() })
	if err != nil || len(e.AllMessages()) != total {
		tb.Fatalf("邮件数量不符 %v", err)
	}
	return calls
}

func TestFullFolderPublishesOncePerPage(t *testing.T) {
	if n := runFullFolder(t, 125); n != 3 {
		t.Fatalf("期望每页只刷新一次，实际 %d", n)
	}
}

func BenchmarkFullFolderSnapshots(b *testing.B) {
	for b.Loop() {
		b.ReportMetric(float64(runFullFolder(b, 3000)), "刷新/轮")
	}
}

// 当前页尚未返回 SyncResult 时，已经交给进度回调的完整邮件也应保留。
func TestFullFolderCancelKeepsReceivedBatch(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	a := AccountConfig{ID: "partial", Provider: ProviderIMAP, Email: "a@example.com"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.SetProviderForTest(a, &incrementalStubProvider{syncFn: func(ctx context.Context, o SyncOptions) (*SyncResult, error) {
		o.OnBatch([]Message{{ID: "partial:1", AccountID: a.ID, RemoteID: "Archive\x001", FolderRole: RoleArchive, FolderIDs: []string{"Archive"}, BodyText: "完整邮件"}})
		cancel()
		return nil, ctx.Err()
	}})
	prog, err := e.SyncFolderAll(ctx, a.ID, "Archive", nil, nil)
	if err != context.Canceled || prog.Synced != 1 {
		t.Fatalf("取消结果 %v %v", prog, err)
	}
	_, msgs, err := e.db.LoadAccountCache(a.ID)
	if err != nil || len(msgs) != 1 || len(e.AllMessages()) != 1 || e.LoadMessageText(msgs[0]) != "完整邮件" {
		t.Fatal("取消时丢失已接收的邮件")
	}
}
