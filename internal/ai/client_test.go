package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPresets(t *testing.T) {
	if len(AllPresets) != 6 {
		t.Fatalf("期望 6 个预设服务商，实际为 %d", len(AllPresets))
	}
	ds := PresetByID("deepseek")
	if ds.BaseURL != "https://api.deepseek.com/v1" || ds.DefaultModel != "deepseek-chat" {
		t.Fatalf("DeepSeek 预设不符合预期: %+v", ds)
	}
	qwen := PresetByID("QWEN")
	if qwen.ID != "qwen" || qwen.DefaultModel != "qwen-plus" {
		t.Fatalf("通义千问预设匹配失败: %+v", qwen)
	}
	unknown := PresetByID("not-exists")
	if unknown.ID != "custom" {
		t.Fatalf("未知预设应回退 custom，实际为 %q", unknown.ID)
	}
}

func TestTestConnectionSuccessAndTrailingSlash(t *testing.T) {
	var gotPath, gotAuth string
	var gotMaxTokens int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var req chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解码请求失败: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		gotMaxTokens = req.MaxTokens
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"deepseek-chat","choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	}))
	defer srv.Close()

	cfg := Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1/",
		Model:    "deepseek-chat",
	}
	if err := TestConnection(context.Background(), cfg, "sk-test-token"); err != nil {
		t.Fatalf("TestConnection 预期成功，返回错误: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("请求路径不正确: got=%q, want=/v1/chat/completions", gotPath)
	}
	if gotAuth != "Bearer sk-test-token" {
		t.Fatalf("Authorization 头不正确: got=%q", gotAuth)
	}
	if gotMaxTokens != 16 {
		t.Fatalf("max_tokens 应为 16，实际为 %d", gotMaxTokens)
	}
}

func TestTestConnectionLocalhostAllowsEmptyKey(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"llama3","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()

	cfg := Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1",
		Model:    "llama3",
	}
	if err := TestConnection(context.Background(), cfg, ""); err != nil {
		t.Fatalf("本地服务允许空 API Key，实际失败: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("空 API Key 不应发送 Authorization 头，实际收到: %q", gotAuth)
	}
}

func TestTestConnectionRemoteRequiresKey(t *testing.T) {
	err := TestConnection(context.Background(), Config{
		Provider: "deepseek",
		BaseURL:  "https://api.deepseek.com/v1",
		Model:    "deepseek-chat",
	}, "")
	if err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("远端服务缺失 API Key 应返回明确中文提示，实际: %v", err)
	}
}

func TestTestConnectionHTTP401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided","type":"invalid_request_error"}}`))
	}))
	defer srv.Close()

	err := TestConnection(context.Background(), Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1",
		Model:    "gpt-4o-mini",
	}, "sk-wrong")
	if err == nil {
		t.Fatal("期望 401 返回错误，实际为 nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "401") || !strings.Contains(msg, "API Key") || !strings.Contains(msg, "Incorrect API key provided") {
		t.Fatalf("401 错误提示不清晰: %q", msg)
	}
}

func TestTestConnectionHTTP404And429(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{http.StatusNotFound, "404"},
		{http.StatusTooManyRequests, "429"},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.code)
			_, _ = w.Write([]byte(`{"error":{"message":"rate or route error"}}`))
		}))
		err := TestConnection(context.Background(), Config{
			Provider: "custom",
			BaseURL:  srv.URL + "/v1",
			Model:    "test-model",
		}, "sk-test")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("状态码 %d 期望报错包含 %q，实际: %v", tc.code, tc.want, err)
		}
	}
}

func TestSummarizeEmailFencedJSON(t *testing.T) {
	var receivedUserMsg string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解码请求失败: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.Messages) >= 2 {
			receivedUserMsg = req.Messages[1].Content
		}
		fenced := "```json\n{\"points\":[\"周五下午 3 点评审新版发布方案\",\"请提前确认客户端增量更新清单\",\"如有冲突请今天内告知\"],\"replies\":[\"收到，我会准时参会并提前核对更新清单。\",\"周五下午 3 点我有冲突，方便改到 4 点吗？\"]}\n```"
		resp := map[string]any{
			"model": "deepseek-chat",
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"role":    "assistant",
						"content": fenced,
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	// 构造超过 6000 runes 的超长正文，验证截断逻辑
	longBody := strings.Repeat("项目进度同步内容", 1000) // 8000 runes
	res, err := SummarizeEmail(
		context.Background(),
		Config{Provider: "custom", BaseURL: srv.URL + "/v1", Model: "deepseek-chat"},
		"sk-test",
		"周五发布评审会议",
		"alice@example.com",
		longBody,
	)
	if err != nil {
		t.Fatalf("SummarizeEmail 返回错误: %v", err)
	}
	if res.Model != "deepseek-chat" {
		t.Fatalf("模型字段不符合预期: %q", res.Model)
	}
	if len(res.Points) != 3 {
		t.Fatalf("期望 3 条摘要要点，实际 %d: %+v", len(res.Points), res.Points)
	}
	if len(res.Replies) != 2 {
		t.Fatalf("期望 2 条回复建议，实际 %d: %+v", len(res.Replies), res.Replies)
	}
	// 验证发送给模型的正文被截断到安全上限以内（主题+发件人元数据极短）
	if utf8.RuneCountInString(receivedUserMsg) > maxBodyRunes+200 {
		t.Fatalf("超长邮件正文未被安全截断，发送长度=%d runes", utf8.RuneCountInString(receivedUserMsg))
	}
}

func TestSummarizeEmailFallbackPlainLines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"model": "custom-model",
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"role":    "assistant",
						"content": "- 验证码为 839201，5 分钟内有效\n- 若非本人操作请忽略\n- 系统自动发送无需回复\n- 第四条应被截断",
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	res, err := SummarizeEmail(
		context.Background(),
		Config{Provider: "custom", BaseURL: srv.URL + "/v1", Model: "custom-model"},
		"",
		"登录验证码",
		"noreply@example.com",
		"您的验证码是 839201",
	)
	if err != nil {
		t.Fatalf("降级解析不应报错，实际: %v", err)
	}
	if len(res.Points) != 3 {
		t.Fatalf("降级后最多保留 3 条要点，实际 %d: %+v", len(res.Points), res.Points)
	}
	if res.Points[0] != "验证码为 839201，5 分钟内有效" {
		t.Fatalf("未能正确清洗列表前缀: %q", res.Points[0])
	}
	if len(res.Replies) != 0 {
		t.Fatalf("降级路径下 replies 应为空，实际: %+v", res.Replies)
	}
}
