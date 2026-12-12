package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOpenAIReasoningModelUsesMaxCompletionTokensWithoutTemperature(t *testing.T) {
	var rawBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&rawBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"o4-mini","choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()

	cfg := Config{Provider: "openai", BaseURL: srv.URL + "/v1", Model: "o4-mini"}
	if err := TestConnection(context.Background(), cfg, "sk-test"); err != nil {
		t.Fatalf("TestConnection for o4-mini failed: %v", err)
	}
	if _, hasOld := rawBody["max_tokens"]; hasOld {
		t.Fatalf("o4-mini 不应发送 max_tokens: %+v", rawBody)
	}
	if _, hasTemp := rawBody["temperature"]; hasTemp {
		t.Fatalf("o4-mini 不应发送 temperature: %+v", rawBody)
	}
	if got, ok := rawBody["max_completion_tokens"].(float64); !ok || int(got) != 16 {
		t.Fatalf("o4-mini 应发送 max_completion_tokens=16，实际 %+v", rawBody)
	}
}

func TestSummarizeNeverExposesRawReasoningContentOnEmptyContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"deepseek-reasoner","choices":[{"finish_reason":"length","message":{"content":"","reasoning_content":"这是内部思考草稿不应该直接展示给用户"}}]}`))
	}))
	defer srv.Close()

	cfg := Config{Provider: "deepseek", BaseURL: srv.URL + "/v1", Model: "deepseek-reasoner"}
	res, err := SummarizeEmail(context.Background(), cfg, "sk-test", "会议纪要", "a@example.com", "明天上午十点开会")
	if err == nil || res != nil {
		t.Fatalf("content 为空且仅有 reasoning_content 时必须返回错误而非吐思考链，实际 res=%+v err=%v", res, err)
	}
	if !strings.Contains(err.Error(), "思考过程") {
		t.Fatalf("错误提示应清晰说明模型未生成最终摘要，实际 err=%v", err)
	}
}

func TestBuildURLsPreserveQueryParams(t *testing.T) {
	base := "https://azure.example.com/openai/deployments/gpt?api-version=2024-06-01"
	chatURL, err := buildChatCompletionsURL(base)
	if err != nil {
		t.Fatalf("buildChatCompletionsURL failed: %v", err)
	}
	if chatURL != "https://azure.example.com/openai/deployments/gpt/chat/completions?api-version=2024-06-01" {
		t.Fatalf("带 query 的 chat URL 拼接异常: %s", chatURL)
	}
	modelsURL, err := buildModelsURL(base)
	if err != nil {
		t.Fatalf("buildModelsURL failed: %v", err)
	}
	if modelsURL != "https://azure.example.com/openai/deployments/gpt/models?api-version=2024-06-01" {
		t.Fatalf("带 query 的 models URL 拼接异常: %s", modelsURL)
	}
}

func TestNewHTTPClientReusesSharedTransport(t *testing.T) {
	c1 := newHTTPClient("https://api.openai.com/v1/models", 10*time.Second)
	c2 := newHTTPClient("https://api.deepseek.com/v1/models", 15*time.Second)
	if c1.Transport != c2.Transport {
		t.Fatal("多次远端 AI 请求应复用同一共享 Transport 连接池")
	}
	l1 := newHTTPClient("http://127.0.0.1:11434/v1/models", 10*time.Second)
	l2 := newHTTPClient("http://localhost:11434/v1/models", 10*time.Second)
	if l1.Transport != l2.Transport || l1.Transport == c1.Transport {
		t.Fatal("本地回环应复用独立直连 Transport，且与远端代理 Transport 隔离")
	}
}
