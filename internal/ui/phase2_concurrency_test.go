package ui

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestBackgroundSnapshotTracksMainThreadChanges(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	m := NewMailModel(eng, false)
	m.SetAutoSyncMinutes(15)
	m.SetNotifyPreview(false)
	m.SetNotifySound(false)

	snap := m.BackgroundSnapshot()
	if snap.AutoSyncMinutes != 15 || snap.NotifyPreview || snap.NotifySound {
		t.Fatalf("后台不可变快照未同步主线程最新设置: %+v", snap)
	}
}

func TestSelectAIProviderCancelsInFlightFetch(t *testing.T) {
	var canceled atomic.Bool
	entered := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			canceled.Store(true)
		case <-time.After(3 * time.Second):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"stale-model"}]}`))
		}
	}))
	defer srv.Close()

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	m := NewMailModel(eng, false)
	m.aiProvider.Set("custom")
	m.aiBaseURL.Set(srv.URL + "/v1")
	m.FetchAIModels()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 FetchAIModels 发起请求超时")
	}

	// 切换供应商应立刻取消旧请求并重置加载态
	m.SelectAIProvider("openai")
	if m.aiModelsLoading.Peek() {
		t.Fatal("切换供应商后应立即清除旧的 aiModelsLoading 状态")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !canceled.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !canceled.Load() {
		t.Fatal("切换供应商后未取消在途的 FetchAIModels 请求")
	}
	if len(m.aiAvailableModels.Peek()) != 0 {
		t.Fatalf("旧供应商模型列表不应污染新供应商: %+v", m.aiAvailableModels.Peek())
	}
}

func TestComposeSessionIDGuardsStaleReset(t *testing.T) {
	m := NewMailModel(nil, true)
	id0 := m.composeSessionID
	m.resetComposeFields()
	if m.composeSessionID != id0+1 {
		t.Fatalf("resetComposeFields 应递增 composeSessionID: got=%d want=%d", m.composeSessionID, id0+1)
	}
}
