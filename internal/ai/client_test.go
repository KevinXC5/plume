package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPresets(t *testing.T) {
	if len(AllPresets) != 9 {
		t.Fatalf("期望 9 个预设服务商，实际为 %d", len(AllPresets))
	}
	if AllPresets[0].ID != "deepseek" {
		t.Fatalf("首项预设应保持 deepseek，实际为 %q", AllPresets[0].ID)
	}
	if AllPresets[len(AllPresets)-1].ID != "custom" {
		t.Fatalf("末项预设应保持 custom，实际为 %q", AllPresets[len(AllPresets)-1].ID)
	}

	ds := PresetByID("deepseek")
	if ds.BaseURL != "https://api.deepseek.com/v1" || ds.DefaultModel != "deepseek-flash" || !ds.RequiresKey || ds.KeyHelpURL == "" || len(ds.SuggestedModels) == 0 {
		t.Fatalf("DeepSeek 预设不符合预期: %+v", ds)
	}
	qwen := PresetByID("QWEN")
	if qwen.ID != "qwen" || qwen.DefaultModel != "qwen-plus" || !qwen.RequiresKey || len(qwen.SuggestedModels) == 0 {
		t.Fatalf("通义千问预设匹配失败: %+v", qwen)
	}
	sf := PresetByID("siliconflow")
	if sf.ID != "siliconflow" || sf.BaseURL != "https://api.siliconflow.cn/v1" || sf.DefaultModel != "deepseek-ai/DeepSeek-V3" || !sf.RequiresKey || sf.KeyHelpURL == "" || len(sf.SuggestedModels) == 0 {
		t.Fatalf("硅基流动预设不符合预期: %+v", sf)
	}
	ms := PresetByID("moonshot")
	if ms.ID != "moonshot" || ms.BaseURL != "https://api.moonshot.cn/v1" || ms.DefaultModel != "moonshot-v1-8k" || !ms.RequiresKey || ms.KeyHelpURL == "" || len(ms.SuggestedModels) == 0 {
		t.Fatalf("Moonshot 预设不符合预期: %+v", ms)
	}
	ol := PresetByID("ollama")
	if ol.ID != "ollama" || ol.BaseURL != "http://127.0.0.1:11434/v1" || ol.DefaultModel != "qwen2.5:7b" || ol.RequiresKey || ol.KeyHelpURL != "" || len(ol.SuggestedModels) == 0 {
		t.Fatalf("Ollama 预设不符合预期: %+v", ol)
	}
	unknown := PresetByID("not-exists")
	if unknown.ID != "custom" {
		t.Fatalf("未知预设应回退 custom，实际为 %q", unknown.ID)
	}
	empty := PresetByID("")
	if empty.ID != "deepseek" {
		t.Fatalf("空 ID 应返回 deepseek，实际为 %q", empty.ID)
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

func TestTestConnectionWithLatency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(15 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-latency","model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()

	latency, err := TestConnectionWithLatency(context.Background(), Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1",
		Model:    "gpt-4o-mini",
	}, "sk-latency")
	if err != nil {
		t.Fatalf("TestConnectionWithLatency 预期成功，实际报错: %v", err)
	}
	if latency < 10*time.Millisecond {
		t.Fatalf("期望耗时 >= 10ms，实际为 %v", latency)
	}

	// 校验失败时直接返回 0 耗时与参数错误
	zeroLatency, err := TestConnectionWithLatency(context.Background(), Config{
		Provider: "openai",
		BaseURL:  "https://api.openai.com/v1",
		Model:    "gpt-4o-mini",
	}, "")
	if err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("缺失 API Key 应返回错误，实际: %v", err)
	}
	if zeroLatency != 0 {
		t.Fatalf("参数校验失败耗时应为 0，实际: %v", zeroLatency)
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

func TestListModelsOpenAIAndFilterSort(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"object": "list",
			"data": [
				{"id": "gpt-4o"},
				{"id": "text-embedding-3-small"},
				{"id": "tts-1-hd"},
				{"id": "whisper-1"},
				{"id": "dall-e-3"},
				{"id": "omni-moderation-latest"},
				{"id": "bge-rerank-v2-m3"},
				{"id": "gpt-4o-audio-preview"},
				{"id": "gpt-4o-realtime-preview"},
				{"id": "custom-image-gen-v1"},
				{"id": "deepseek-chat"},
				{"id": "gpt-4o"},
				{"id": "claude-3.5-sonnet"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := ListModels(context.Background(), Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1/",
	}, "sk-list-test")
	if err != nil {
		t.Fatalf("ListModels 预期成功，返回错误: %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != "/v1/models" {
		t.Fatalf("请求方法或路径不正确: method=%q path=%q", gotMethod, gotPath)
	}
	if gotAuth != "Bearer sk-list-test" {
		t.Fatalf("Authorization 头不正确: got=%q", gotAuth)
	}
	want := []string{"claude-3.5-sonnet", "deepseek-chat", "gpt-4o"}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("过滤排序结果不符: got=%v, want=%v", models, want)
	}
}

func TestListModelsFilterFallbackAllNonChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id": "whisper-1"},
				{"id": "text-embedding-3-large"},
				{"id": "whisper-1"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := ListModels(context.Background(), Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1",
	}, "")
	if err != nil {
		t.Fatalf("全为非对话模型时不应报错，实际: %v", err)
	}
	want := []string{"text-embedding-3-large", "whisper-1"}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("过滤后为空应回退保留原始去重排序列表: got=%v, want=%v", models, want)
	}
}

func TestListModelsOllamaTagsFallback(t *testing.T) {
	var paths []string
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		auths = append(auths, r.Header.Get("Authorization"))
		if r.URL.Path == "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"not found"}}`))
			return
		}
		if r.URL.Path == "/api/tags" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"models": [
					{"name": "qwen2.5:14b"},
					{"name": "nomic-embed-text:latest"},
					{"name": "deepseek-r1:8b"},
					{"name": "qwen2.5:14b"}
				]
			}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	models, err := ListModels(context.Background(), Config{
		Provider: "ollama",
		BaseURL:  srv.URL + "/v1",
	}, "")
	if err != nil {
		t.Fatalf("Ollama /api/tags 回退预期成功，实际报错: %v", err)
	}
	wantPaths := []string{"/v1/models", "/api/tags"}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("请求路径序列不符: got=%v, want=%v", paths, wantPaths)
	}
	for _, a := range auths {
		if a != "" {
			t.Fatalf("本地免 Key 不应携带 Authorization 头，实际: %q", a)
		}
	}
	wantModels := []string{"deepseek-r1:8b", "qwen2.5:14b"}
	if !reflect.DeepEqual(models, wantModels) {
		t.Fatalf("Ollama 回退模型列表不符: got=%v, want=%v", models, wantModels)
	}
}

func TestListModelsHTTP401AndValidation(t *testing.T) {
	// 远端无 Key 报错
	if _, err := ListModels(context.Background(), Config{
		Provider: "openai",
		BaseURL:  "https://api.openai.com/v1",
	}, ""); err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("远端拉取模型缺失 API Key 应明确报错，实际: %v", err)
	}

	// 空 BaseURL（custom）报错
	if _, err := ListModels(context.Background(), Config{
		Provider: "custom",
		BaseURL:  "",
	}, "sk-test"); err == nil || !strings.Contains(err.Error(), "Base URL") {
		t.Fatalf("空 BaseURL 应明确报错，实际: %v", err)
	}

	// 401 鉴权报错
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	_, err := ListModels(context.Background(), Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1",
	}, "sk-bad")
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("401 鉴权报错不符合预期: %v", err)
	}
}

func TestListModelsLocalhostAllowsEmptyKey(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"llama3.2:latest"}]}`))
	}))
	defer srv.Close()

	models, err := ListModels(context.Background(), Config{
		Provider: "custom",
		BaseURL:  srv.URL + "/v1",
	}, "")
	if err != nil {
		t.Fatalf("本地服务拉取模型允许免 Key，实际报错: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("空 Key 不应发送 Authorization 头，实际: %q", gotAuth)
	}
	if !reflect.DeepEqual(models, []string{"llama3.2:latest"}) {
		t.Fatalf("返回模型不符: %v", models)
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

func TestSummarizeEmailLanguageStyleCustomPrompt(t *testing.T) {
	cases := []struct {
		name           string
		language       string
		style          string
		customPrompt   string
		wantSubstrings []string
		wantMaxTokens  int
		responsePoints []string
		wantPointCount int
	}{
		{
			name:         "英文详细解读与自定义指令",
			language:     "en",
			style:        "detailed",
			customPrompt: "重点提取截止日期、金额和需要我回复的事项",
			wantSubstrings: []string{
				"English",
				"详细解读",
				"重点提取截止日期、金额和需要我回复的事项",
			},
			wantMaxTokens:  3072,
			responsePoints: []string{"Point 1", "Point 2", "Point 3", "Point 4", "Point 5"},
			wantPointCount: 5,
		},
		{
			name:         "跟随语言与行动待办风格",
			language:     "auto",
			style:        "action",
			customPrompt: "",
			wantSubstrings: []string{
				"跟随邮件正文",
				"行动待办",
			},
			wantMaxTokens:  2560,
			responsePoints: []string{"确认合同条款", "周五前签署回传", "同步财务付款", "安排启动会"},
			wantPointCount: 4,
		},
		{
			name:         "默认中文精炼风格",
			language:     "",
			style:        "",
			customPrompt: "",
			wantSubstrings: []string{
				"简体中文",
				"精炼要点",
			},
			wantMaxTokens:  2048,
			responsePoints: []string{"要点1", "要点2", "要点3", "要点4"},
			wantPointCount: 3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotSystemPrompt string
			var gotMaxTokens int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req chatCompletionRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("解码请求失败: %v", err)
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				if len(req.Messages) > 0 {
					gotSystemPrompt = req.Messages[0].Content
				}
				gotMaxTokens = req.MaxTokens

				contentBytes, _ := json.Marshal(map[string]any{
					"points":  tc.responsePoints,
					"replies": []string{"收到，马上处理。"},
				})
				resp := map[string]any{
					"model": "gpt-4o-mini",
					"choices": []map[string]any{
						{
							"message": map[string]string{
								"role":    "assistant",
								"content": string(contentBytes),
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
				Config{
					Provider:     "custom",
					BaseURL:      srv.URL + "/v1",
					Model:        "gpt-4o-mini",
					Language:     tc.language,
					Style:        tc.style,
					CustomPrompt: tc.customPrompt,
				},
				"sk-test",
				"Q4 预算审批",
				"finance@example.com",
				"请于本周五前确认 50,000 元 Q4 预算并回复审批意见。",
			)
			if err != nil {
				t.Fatalf("SummarizeEmail 返回错误: %v", err)
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(gotSystemPrompt, sub) {
					t.Fatalf("System Prompt 缺少预期内容 %q，实际 Prompt:\n%s", sub, gotSystemPrompt)
				}
			}
			if gotMaxTokens != tc.wantMaxTokens {
				t.Fatalf("MaxTokens 不符合预期: got=%d, want=%d", gotMaxTokens, tc.wantMaxTokens)
			}
			if len(res.Points) != tc.wantPointCount {
				t.Fatalf("返回要点数量不符: got=%d, want=%d", len(res.Points), tc.wantPointCount)
			}
		})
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

func TestSummarizeEmailReasoningRetryAndArrayContent(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req chatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			// 模拟推理模型第一次思考链用完 max_tokens，content 为空且 finish_reason=length
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "deepseek-flash",
				"choices": []map[string]any{
					{
						"finish_reason": "length",
						"message": map[string]any{
							"role":              "assistant",
							"content":           "",
							"reasoning_content": "先分析周报市场指标与科创指标...",
						},
					},
				},
			})
			return
		}
		if req.MaxTokens != 4096 {
			t.Errorf("重试时应放宽 max_tokens 至 4096，实际=%d", req.MaxTokens)
		}
		// 第二次模拟数组分段 content 返回
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "deepseek-flash",
			"choices": []map[string]any{
				{
					"finish_reason": "stop",
					"message": map[string]any{
						"role": "assistant",
						"content": []map[string]string{
							{"type": "text", "text": `{"points":["市场收入完成 1059 万","科创专利累计提交 12 篇"],"replies":["周报已阅，辛苦团队！"]}`},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	res, err := SummarizeEmail(
		context.Background(),
		Config{Provider: "deepseek", BaseURL: srv.URL + "/v1", Model: "deepseek-flash"},
		"sk-test",
		"有线产品团队周报",
		"team@example.com",
		"一、市场指标：合计 1059 万；二、科创指标：专利 12 篇。",
	)
	if err != nil {
		t.Fatalf("推理模型截断重试应成功，实际报错: %v", err)
	}
	if calls != 2 {
		t.Fatalf("预期触发 2 次请求（首次截断 + 自动放宽重试），实际=%d", calls)
	}
	if len(res.Points) != 2 || res.Points[0] != "市场收入完成 1059 万" {
		t.Fatalf("摘要解析异常: %+v", res)
	}
}

func TestParseSummaryMarkdownDelimiterAndBrokenJSON(t *testing.T) {
	// 1. 新协议：纯 Markdown 自然段落 + ---REPLIES---
	mdResp := "本周核心数据已计收收入 **1059.37 万元**，整体完成率偏低，Q4 冲收压力较大。\n\n重点推进中，\"目标系统协同机会分析\" Skill 已迁入主工程。\n\n---REPLIES---\n收到周报，数据与进展已了解，辛苦团队！"
	r1 := parseSummaryContentWithLimit(mdResp, 3)
	if !strings.Contains(r1.Summary, `"目标系统协同机会分析"`) || strings.Contains(r1.Summary, "---REPLIES---") {
		t.Fatalf("Markdown 分隔协议解析异常: %+v", r1)
	}
	if len(r1.Replies) != 1 || r1.Replies[0] != "收到周报，数据与进展已了解，辛苦团队！" {
		t.Fatalf("回复解析异常: %+v", r1.Replies)
	}

	// 2. 容错：模型返回含未转义英文双引号的损坏 JSON，绝不能把 {"summary":...} 原样吐给用户
	broken := `{"summary":"第一段总结。\n\n团队建设中，"目标系统协同机会分析" Skill 已迁入主工程。","replies":["收到周报，辛苦了。"]}`
	r2 := parseSummaryContentWithLimit(broken, 3)
	if strings.Contains(r2.Summary, `{"summary"`) || !strings.Contains(r2.Summary, `"目标系统协同机会分析"`) {
		t.Fatalf("损坏 JSON 容错提取失败: %+v", r2)
	}
	if !strings.Contains(r2.Summary, "\n\n") {
		t.Fatalf("转义换行符未还原: %q", r2.Summary)
	}
	if len(r2.Replies) != 1 || r2.Replies[0] != "收到周报，辛苦了。" {
		t.Fatalf("损坏 JSON 的 replies 提取失败: %+v", r2.Replies)
	}
}
