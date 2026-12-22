package ui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

type attachmentDownloadMockProvider struct {
	snoozeAndDraftMockProvider
	payload       []byte
	downloadCount atomic.Int32
}

func (p *attachmentDownloadMockProvider) DownloadAttachment(_ context.Context, _, _ string) ([]byte, error) {
	p.downloadCount.Add(1)
	return append([]byte(nil), p.payload...), nil
}

func TestSaveAttachmentToFileDoesNotLeaveCacheCopy(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-attach",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮箱",
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	content := []byte("OneCyber5G专网能力调用接口规范内容")
	prov := &attachmentDownloadMockProvider{payload: content}
	eng.SetProviderForTest(acct, prov)

	m := NewMailModel(eng, false)
	msg := mail.Message{
		ID:        acct.ID + ":INBOX\x0042",
		RemoteID:  "INBOX\x0042",
		AccountID: acct.ID,
		Provider:  mail.ProviderIMAP,
	}
	att := mail.Attachment{
		ID:       "part-2",
		Filename: "OneCyber5G专网能力调用接口规范V1.0.28.docx",
		Size:     int64(len(content)),
	}

	targetDir := t.TempDir()
	target := filepath.Join(targetDir, att.Filename)
	saved, err := m.saveAttachmentToFile(context.Background(), msg, att, func() string { return target })
	if err != nil {
		t.Fatalf("saveAttachmentToFile failed: %v", err)
	}
	if saved != target {
		t.Fatalf("saved=%q, want %q", saved, target)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target failed: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("target content mismatch: got %q", got)
	}
	if prov.downloadCount.Load() != 1 {
		t.Fatalf("downloadCount=%d, want 1", prov.downloadCount.Load())
	}
	// 另存为/下载后，不应在缓存目录留下副本
	if _, err := os.Stat(st.AttachmentsDir()); !os.IsNotExist(err) {
		t.Fatalf("expected cache attachments dir not created, stat err=%v", err)
	}
	// 应记录已保存路径，供后续打开/复制/访达定位直接复用
	if recorded := m.lookupSavedAttachmentPath(msg, att); recorded != target {
		t.Fatalf("lookupSavedAttachmentPath=%q, want %q", recorded, target)
	}
}

func TestSaveAttachmentToFileReusesExistingCacheAndHandlesSameFile(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-attach-cache",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮箱",
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	content := []byte("cached-attachment-body-bytes")
	prov := &attachmentDownloadMockProvider{payload: content}
	eng.SetProviderForTest(acct, prov)

	m := NewMailModel(eng, false)
	msg := mail.Message{
		ID:        acct.ID + ":INBOX\x0043",
		RemoteID:  "INBOX\x0043",
		AccountID: acct.ID,
		Provider:  mail.ProviderIMAP,
	}
	att := mail.Attachment{
		ID:       "part-3",
		Filename: "spec.pdf",
		Size:     int64(len(content)),
	}

	// 模拟先通过「打开/复制」触发本地缓存
	cachedPath, err := m.ensureAttachmentCached(context.Background(), msg, att)
	if err != nil {
		t.Fatalf("ensureAttachmentCached failed: %v", err)
	}
	if prov.downloadCount.Load() != 1 {
		t.Fatalf("downloadCount=%d, want 1", prov.downloadCount.Load())
	}

	// 再执行保存时应直接复用本地缓存，不重复下载
	target := filepath.Join(t.TempDir(), "nested", att.Filename)
	if _, err := m.saveAttachmentToFile(context.Background(), msg, att, func() string { return target }); err != nil {
		t.Fatalf("saveAttachmentToFile from cache failed: %v", err)
	}
	if prov.downloadCount.Load() != 1 {
		t.Fatalf("expected cache reuse without re-download, got downloadCount=%d", prov.downloadCount.Load())
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target failed: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("target content mismatch: got %q", got)
	}

	// 若用户把另存为路径指向缓存文件自身，不应将其截断清空
	if _, err := m.saveAttachmentToFile(context.Background(), msg, att, func() string { return cachedPath }); err != nil {
		t.Fatalf("saveAttachmentToFile to same path failed: %v", err)
	}
	sameGot, err := os.ReadFile(cachedPath)
	if err != nil {
		t.Fatalf("read cachedPath failed: %v", err)
	}
	if !bytes.Equal(sameGot, content) {
		t.Fatalf("cachedPath content corrupted after same-file save: got %q", sameGot)
	}
}
