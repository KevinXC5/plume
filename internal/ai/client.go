package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/netproxy"
)

const (
	maxBodyRunes             = 6000
	maxCustomPromptRunes     = 1000
	maxErrorBodyBytes        = 8 * 1024
	maxResponseBodyBytes     = 2 * 1024 * 1024
	maxSummaryPoints         = 3
	maxSummaryPointsAction   = 4
	maxSummaryPointsDetailed = 5
	maxSummaryReplies        = 3
)

// ProviderPreset 描述内置 OpenAI 兼容模型服务商预设。
type ProviderPreset struct {
	ID              string
	Name            string
	BaseURL         string
	DefaultModel    string
	PlaceholderKey  string
	SuggestedModels []string // 推荐常用模型清单，用于 UI 一键切换与离线参考
	KeyHelpURL      string   // 官网 API Key 控制台地址，空串表示无需 Key
	RequiresKey     bool     // 是否需要 API Key（如本地 Ollama 为 false）
}

// AllPresets 列出内置支持的模型服务商预设。
// 注意：首项保持为 deepseek（默认预设），末项保持为 custom（未知 ID 回退项）。
var AllPresets = []ProviderPreset{
	{
		ID:             "deepseek",
		Name:           "DeepSeek",
		BaseURL:        "https://api.deepseek.com/v1",
		DefaultModel:   "deepseek-chat",
		PlaceholderKey: "sk-...",
		SuggestedModels: []string{
			"deepseek-chat",
			"deepseek-reasoner",
		},
		KeyHelpURL:  "https://platform.deepseek.com/api_keys",
		RequiresKey: true,
	},
	{
		ID:             "openai",
		Name:           "OpenAI",
		BaseURL:        "https://api.openai.com/v1",
		DefaultModel:   "gpt-4o-mini",
		PlaceholderKey: "sk-...",
		SuggestedModels: []string{
			"gpt-4o-mini",
			"gpt-4o",
			"gpt-4.1-mini",
			"gpt-4.1",
			"o4-mini",
		},
		KeyHelpURL:  "https://platform.openai.com/api-keys",
		RequiresKey: true,
	},
	{
		ID:             "qwen",
		Name:           "通义千问",
		BaseURL:        "https://dashscope.aliyuncs.com/compatible-mode/v1",
		DefaultModel:   "qwen-plus",
		PlaceholderKey: "sk-...",
		SuggestedModels: []string{
			"qwen-plus",
			"qwen-turbo",
			"qwen-max",
			"qwen-long",
		},
		KeyHelpURL:  "https://bailian.console.aliyun.com/?apiKey=1",
		RequiresKey: true,
	},
	{
		ID:             "zhipu",
		Name:           "智谱 GLM",
		BaseURL:        "https://open.bigmodel.cn/api/paas/v4",
		DefaultModel:   "glm-4-flash",
		PlaceholderKey: "请输入智谱 API Key",
		SuggestedModels: []string{
			"glm-4-flash",
			"glm-4-air",
			"glm-4-plus",
			"glm-4-long",
		},
		KeyHelpURL:  "https://open.bigmodel.cn/usercenter/apikeys",
		RequiresKey: true,
	},
	{
		ID:             "siliconflow",
		Name:           "硅基流动",
		BaseURL:        "https://api.siliconflow.cn/v1",
		DefaultModel:   "deepseek-ai/DeepSeek-V3",
		PlaceholderKey: "sk-...",
		SuggestedModels: []string{
			"deepseek-ai/DeepSeek-V3",
			"deepseek-ai/DeepSeek-R1",
			"Qwen/Qwen2.5-72B-Instruct",
			"Qwen/Qwen2.5-7B-Instruct",
		},
		KeyHelpURL:  "https://cloud.siliconflow.cn/account/ak",
		RequiresKey: true,
	},
	{
		ID:             "moonshot",
		Name:           "Moonshot Kimi",
		BaseURL:        "https://api.moonshot.cn/v1",
		DefaultModel:   "moonshot-v1-8k",
		PlaceholderKey: "sk-...",
		SuggestedModels: []string{
			"moonshot-v1-8k",
			"moonshot-v1-32k",
			"moonshot-v1-128k",
			"kimi-k2-0711-preview",
		},
		KeyHelpURL:  "https://platform.moonshot.cn/console/api-keys",
		RequiresKey: true,
	},
	{
		ID:             "openrouter",
		Name:           "OpenRouter",
		BaseURL:        "https://openrouter.ai/api/v1",
		DefaultModel:   "openai/gpt-4o-mini",
		PlaceholderKey: "sk-or-v1-...",
		SuggestedModels: []string{
			"openai/gpt-4o-mini",
			"anthropic/claude-3.5-sonnet",
			"google/gemini-2.5-flash",
			"deepseek/deepseek-chat-v3-0324",
		},
		KeyHelpURL:  "https://openrouter.ai/keys",
		RequiresKey: true,
	},
	{
		ID:             "ollama",
		Name:           "Ollama 本地",
		BaseURL:        "http://127.0.0.1:11434/v1",
		DefaultModel:   "qwen2.5:7b",
		PlaceholderKey: "本地模型无需 API Key",
		SuggestedModels: []string{
			"qwen2.5:7b",
			"qwen2.5:14b",
			"llama3.2:latest",
			"deepseek-r1:8b",
			"gemma3:4b",
		},
		KeyHelpURL:  "",
		RequiresKey: false,
	},
	{
		ID:             "custom",
		Name:           "自定义 OpenAI 兼容",
		BaseURL:        "",
		DefaultModel:   "",
		PlaceholderKey: "本地 Ollama 可留空",
		KeyHelpURL:     "",
		RequiresKey:    true,
	},
}

// PresetByID 按服务商 ID 查询预设；空字符串返回 DeepSeek，未匹配返回 custom 预设。
func PresetByID(id string) ProviderPreset {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return AllPresets[0]
	}
	for _, p := range AllPresets {
		if p.ID == key {
			return p
		}
	}
	return AllPresets[len(AllPresets)-1]
}

// Config 定义 OpenAI 兼容接口的调用参数。
type Config struct {
	Provider     string
	BaseURL      string
	Model        string
	Language     string // 输出语言："auto" 跟随邮件 | "zh" 简体中文 | "en" English，空默认 "zh"
	Style        string // 摘要风格："concise" 精炼要点 | "detailed" 详细解读 | "action" 行动待办，空默认 "concise"
	CustomPrompt string // 用户自定义补充指令
}

// SummaryResult 保存邮件摘要要点与建议回复。
type SummaryResult struct {
	Points  []string `json:"points"`
	Replies []string `json:"replies"`
	Model   string   `json:"model,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
}

type chatCompletionResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *apiErrorBody `json:"error,omitempty"`
}

type modelsListResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
	Error *apiErrorBody `json:"error,omitempty"`
}

type apiErrorEnvelope struct {
	Error   *apiErrorBody `json:"error,omitempty"`
	Message string        `json:"message,omitempty"`
}

type apiErrorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

// nonChatModelKeywords 标识明显的非对话类模型（嵌入、语音、绘图、审核、重排等）。
var nonChatModelKeywords = []string{
	"embedding",
	"embed",
	"tts",
	"whisper",
	"dall-e",
	"moderation",
	"rerank",
	"audio-preview",
	"realtime",
	"image-gen",
	"transcribe",
	"stable-diffusion",
	"sdxl",
	"flux",
	"cogview",
	"wanx",
	"bge-",
	"bce-",
}

// TestConnection 校验配置并向 OpenAI 兼容接口发送极简请求测试连通性。
func TestConnection(ctx context.Context, cfg Config, apiKey string) error {
	_, err := TestConnectionWithLatency(ctx, cfg, apiKey)
	return err
}

// TestConnectionWithLatency 校验配置并测试连通性，同时返回端到端请求耗时。
func TestConnectionWithLatency(ctx context.Context, cfg Config, apiKey string) (time.Duration, error) {
	endpoint, model, key, err := resolveAndValidate(cfg, apiKey)
	if err != nil {
		return 0, err
	}
	temp := 0.0
	reqPayload := chatCompletionRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "user", Content: "Hi"},
		},
		MaxTokens:   16,
		Temperature: &temp,
	}
	start := time.Now()
	_, err = doChatCompletion(ctx, endpoint, key, reqPayload, 20*time.Second)
	elapsed := time.Since(start)
	if err != nil {
		return elapsed, err
	}
	return elapsed, nil
}

// ListModels 向 OpenAI 兼容接口拉取可用对话模型列表，自动过滤非对话模型并去重排序；
// 若指向本地 Ollama（11434 端口或 ollama 预设）且 /models 失败或无结果，自动回退请求 /api/tags。
func ListModels(ctx context.Context, cfg Config, apiKey string) ([]string, error) {
	preset := PresetByID(cfg.Provider)

	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = preset.BaseURL
	}
	if baseURL == "" {
		return nil, errors.New("请填写 API Base URL")
	}

	modelsURL, err := buildModelsURL(baseURL)
	if err != nil {
		return nil, err
	}

	key := strings.TrimSpace(apiKey)
	if key == "" && preset.RequiresKey && !isLoopbackURL(modelsURL) {
		return nil, errors.New("请填写 API Key")
	}

	models, statusCode, primaryErr := fetchModelsFromURL(ctx, modelsURL, key, 15*time.Second)
	if primaryErr == nil && len(models) > 0 {
		return filterAndSortModels(models), nil
	}

	// Ollama 兼容回退：当指向 Ollama 且非明确鉴权/取消错误时，尝试请求原生 /api/tags
	if shouldFallbackOllamaTags(cfg.Provider, baseURL, statusCode, primaryErr, ctx) {
		if tagsURL, urlErr := buildOllamaTagsURL(baseURL); urlErr == nil && tagsURL != modelsURL {
			tagModels, _, tagErr := fetchModelsFromURL(ctx, tagsURL, key, 15*time.Second)
			if tagErr == nil && len(tagModels) > 0 {
				return filterAndSortModels(tagModels), nil
			}
			if primaryErr == nil && tagErr == nil {
				return []string{}, nil
			}
		}
	}

	if primaryErr != nil {
		return nil, primaryErr
	}
	return []string{}, nil
}

// SummarizeEmail 根据配置中的语言、风格与自定义指令生成邮件摘要要点与建议回复。
func SummarizeEmail(ctx context.Context, cfg Config, apiKey, subject, from, body string) (*SummaryResult, error) {
	endpoint, model, key, err := resolveAndValidate(cfg, apiKey)
	if err != nil {
		return nil, err
	}

	cleanSubject := strings.TrimSpace(subject)
	cleanFrom := strings.TrimSpace(from)
	cleanBody := truncateRunes(strings.TrimSpace(body), maxBodyRunes)
	if cleanSubject == "" && cleanBody == "" {
		return nil, errors.New("邮件主题与正文均为空，无法生成摘要")
	}

	style := normalizeSummaryStyle(cfg.Style)
	systemPrompt := buildSummarySystemPrompt(cfg.Language, style, cfg.CustomPrompt)

	var userBuilder strings.Builder
	if cleanSubject != "" {
		userBuilder.WriteString("主题：")
		userBuilder.WriteString(cleanSubject)
		userBuilder.WriteString("\n")
	}
	if cleanFrom != "" {
		userBuilder.WriteString("发件人：")
		userBuilder.WriteString(cleanFrom)
		userBuilder.WriteString("\n")
	}
	userBuilder.WriteString("正文：\n")
	userBuilder.WriteString(cleanBody)

	maxTokens := 512
	maxPoints := maxSummaryPoints
	switch style {
	case "detailed":
		maxTokens = 768
		maxPoints = maxSummaryPointsDetailed
	case "action":
		maxTokens = 640
		maxPoints = maxSummaryPointsAction
	}

	temp := 0.2
	reqPayload := chatCompletionRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userBuilder.String()},
		},
		MaxTokens:   maxTokens,
		Temperature: &temp,
	}

	resp, err := doChatCompletion(ctx, endpoint, key, reqPayload, 60*time.Second)
	if err != nil {
		return nil, err
	}
	if len(resp.Choices) == 0 {
		return nil, errors.New("模型未返回有效内容")
	}
	content := strings.TrimSpace(resp.Choices[0].Message.Content)
	if content == "" {
		return nil, errors.New("模型返回内容为空")
	}

	result := parseSummaryContentWithLimit(content, maxPoints)
	if strings.TrimSpace(resp.Model) != "" {
		result.Model = strings.TrimSpace(resp.Model)
	} else {
		result.Model = model
	}
	return result, nil
}

func normalizeSummaryLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "auto":
		return "auto"
	case "en", "english":
		return "en"
	default:
		return "zh"
	}
}

func normalizeSummaryStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "detailed":
		return "detailed"
	case "action":
		return "action"
	default:
		return "concise"
	}
}

// buildSummarySystemPrompt 根据输出语言、摘要风格与用户补充指令构造结构化 System Prompt。
func buildSummarySystemPrompt(language, style, customPrompt string) string {
	lang := normalizeSummaryLanguage(language)
	st := normalizeSummaryStyle(style)

	var langRule string
	switch lang {
	case "auto":
		langRule = "输出语言自动跟随邮件正文的主体语言（例如中文邮件用简体中文，英文邮件用 English）。"
	case "en":
		langRule = "All points and replies MUST be written in natural, concise English."
	default:
		langRule = "全部使用简体中文输出。"
	}

	var styleRule string
	var replyRule string
	switch st {
	case "detailed":
		styleRule = "摘要风格为「详细解读」：points 输出 3 到 5 条结构化要点，完整覆盖邮件背景、核心结论、关键时间/金额/数据细节及潜在影响。"
		replyRule = "replies 为 0 到 2 条可直接发送的礼貌回复草稿，针对邮件关键问题给出清晰回应。"
	case "action":
		styleRule = "摘要风格为「行动待办」：points 输出 1 到 4 条面向执行的待办要点，优先提取需要收件人处理的任务、截止日期、负责人、审批或确认事项；若邮件仅作知会无待办，则简明说明无需行动的原因。"
		replyRule = "replies 为 0 到 2 条可直接发送的行动导向回复草稿（例如确认接手、同步进度、协调截止时间或请求补充信息）。"
	default:
		styleRule = "摘要风格为「精炼要点」：points 为 1 到 3 条简明扼要的核心要点，不超过 3 条，每条直击重点。"
		replyRule = "replies 为 0 到 2 条可直接发送的礼貌、简短回复草稿。"
	}

	var b strings.Builder
	b.WriteString("你是专业高效的邮件助手。请阅读用户提供的邮件，提炼核心信息并给出可选的回复建议。\n")
	b.WriteString("你必须严格输出一个合法 JSON 对象，格式如下：\n")
	b.WriteString(`{"points":["要点1","要点2"],"replies":["简短回复1","简短回复2"]}`)
	b.WriteString("\n\n要求：\n")
	b.WriteString("1. ")
	b.WriteString(langRule)
	b.WriteString("\n2. ")
	b.WriteString(styleRule)
	b.WriteString("\n3. ")
	b.WriteString(replyRule)
	b.WriteString("\n4. 如果邮件属于系统通知、验证码、账单、物流提醒、订阅推送或营销推广等无需人工回复的邮件，replies 必须返回空数组 []。\n")
	b.WriteString("5. 只输出纯 JSON 对象本身，不要包含 Markdown 代码块或任何额外解释文字。")

	if extra := truncateRunes(strings.TrimSpace(customPrompt), maxCustomPromptRunes); extra != "" {
		b.WriteString("\n\n用户额外补充指令（请在严格保持上述 JSON 输出格式的前提下重点落实）：\n")
		b.WriteString(extra)
	}
	return b.String()
}

// resolveAndValidate 标准化并校验 BaseURL、Model 与 API Key。
func resolveAndValidate(cfg Config, apiKey string) (endpoint, model, key string, err error) {
	preset := PresetByID(cfg.Provider)

	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = preset.BaseURL
	}
	if baseURL == "" {
		return "", "", "", errors.New("请填写 API Base URL")
	}
	endpoint, err = buildChatCompletionsURL(baseURL)
	if err != nil {
		return "", "", "", err
	}

	model = strings.TrimSpace(cfg.Model)
	if model == "" {
		model = preset.DefaultModel
	}
	if model == "" {
		return "", "", "", errors.New("请填写模型名称")
	}

	key = strings.TrimSpace(apiKey)
	if key == "" && preset.RequiresKey && !isLoopbackURL(endpoint) {
		return "", "", "", errors.New("请填写 API Key")
	}
	return endpoint, model, key, nil
}

func validateBaseURL(baseURL string) (*url.URL, string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, "", errors.New("API Base URL 格式无效，请填写完整的 http(s) 地址")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, "", errors.New("API Base URL 必须以 http:// 或 https:// 开头")
	}
	return u, trimmed, nil
}

func buildChatCompletionsURL(baseURL string) (string, error) {
	_, trimmed, err := validateBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(strings.ToLower(trimmed), "/chat/completions") {
		return trimmed, nil
	}
	return trimmed + "/chat/completions", nil
}

func buildModelsURL(baseURL string) (string, error) {
	_, trimmed, err := validateBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/chat/completions") {
		trimmed = trimmed[:len(trimmed)-len("/chat/completions")]
		lower = strings.ToLower(trimmed)
	}
	if strings.HasSuffix(lower, "/models") {
		return trimmed, nil
	}
	return trimmed + "/models", nil
}

func buildOllamaTagsURL(baseURL string) (string, error) {
	_, trimmed, err := validateBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	lower := strings.ToLower(trimmed)
	for _, suffix := range []string{"/chat/completions", "/models"} {
		if strings.HasSuffix(lower, suffix) {
			trimmed = trimmed[:len(trimmed)-len(suffix)]
			lower = strings.ToLower(trimmed)
		}
	}
	if strings.HasSuffix(lower, "/api/tags") {
		return trimmed, nil
	}
	if strings.HasSuffix(lower, "/v1") {
		trimmed = trimmed[:len(trimmed)-len("/v1")]
	}
	return strings.TrimRight(trimmed, "/") + "/api/tags", nil
}

func shouldFallbackOllamaTags(provider, baseURL string, statusCode int, primaryErr error, ctx context.Context) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return false
	}
	if primaryErr != nil && (errors.Is(primaryErr, context.Canceled) || errors.Is(primaryErr, context.DeadlineExceeded)) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(provider), "ollama") {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	return u.Port() == "11434"
}

func fetchModelsFromURL(ctx context.Context, endpoint, apiKey string, timeout time.Duration) ([]string, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := newHTTPClient(endpoint, timeout)
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, 0, errors.New("拉取模型列表超时，请检查网络连接或代理配置")
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return nil, 0, errors.New("请求已取消")
		}
		return nil, 0, fmt.Errorf("连接 AI 服务失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil, resp.StatusCode, formatHTTPError(resp.StatusCode, errBytes)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("读取模型列表响应失败: %w", err)
	}

	var parsed modelsListResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("解析模型列表 JSON 失败: %w", err)
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return nil, resp.StatusCode, fmt.Errorf("AI 服务返回错误: %s", strings.TrimSpace(parsed.Error.Message))
	}

	models := make([]string, 0, len(parsed.Data)+len(parsed.Models))
	for _, item := range parsed.Data {
		if id := strings.TrimSpace(item.ID); id != "" {
			models = append(models, id)
		}
	}
	if len(models) == 0 {
		for _, item := range parsed.Models {
			name := strings.TrimSpace(item.Name)
			if name == "" {
				name = strings.TrimSpace(item.Model)
			}
			if name != "" {
				models = append(models, name)
			}
		}
	}
	return models, resp.StatusCode, nil
}

// filterAndSortModels 过滤明显的非对话模型、去重并按字典序排序；若过滤后为空则保留原始去重列表。
func filterAndSortModels(raw []string) []string {
	seenAll := make(map[string]struct{}, len(raw))
	allUnique := make([]string, 0, len(raw))
	chatUnique := make([]string, 0, len(raw))

	for _, item := range raw {
		id := strings.TrimSpace(item)
		if id == "" {
			continue
		}
		if _, dup := seenAll[id]; dup {
			continue
		}
		seenAll[id] = struct{}{}
		allUnique = append(allUnique, id)
		if !isNonChatModel(id) {
			chatUnique = append(chatUnique, id)
		}
	}

	result := chatUnique
	if len(result) == 0 {
		result = allUnique
	}
	sort.Strings(result)
	return result
}

func isNonChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, kw := range nonChatModelKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// newHTTPClient 创建遵循系统代理的 HTTP 客户端；本地回环地址强制直连。
func newHTTPClient(rawURL string, timeout time.Duration) *http.Client {
	var tr *http.Transport
	if isLoopbackURL(rawURL) {
		tr = http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
	} else if sysTr := netproxy.Transport(); sysTr != nil {
		tr = sysTr.Clone()
	} else {
		tr = http.DefaultTransport.(*http.Transport).Clone()
	}
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.ResponseHeaderTimeout = timeout
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func doChatCompletion(
	ctx context.Context,
	endpoint string,
	apiKey string,
	payload chatCompletionRequest,
	timeout time.Duration,
) (*chatCompletionResponse, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("编码请求失败: %w", err)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := newHTTPClient(endpoint, timeout)
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("请求 AI 服务超时，请检查网络连接或代理配置")
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return nil, errors.New("请求已取消")
		}
		return nil, fmt.Errorf("连接 AI 服务失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil, formatHTTPError(resp.StatusCode, errBytes)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("读取 AI 响应失败: %w", err)
	}
	var parsed chatCompletionResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("解析 AI 响应 JSON 失败: %w", err)
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return nil, fmt.Errorf("AI 服务返回错误: %s", strings.TrimSpace(parsed.Error.Message))
	}
	return &parsed, nil
}

func formatHTTPError(statusCode int, body []byte) error {
	detail := extractAPIErrorMessage(body)
	var base string
	switch statusCode {
	case http.StatusUnauthorized:
		base = "API Key 无效或已过期（HTTP 401）"
	case http.StatusForbidden:
		base = "无权访问该模型或接口（HTTP 403）"
	case http.StatusNotFound:
		base = "接口地址或模型不存在，请检查 Base URL 与模型名称（HTTP 404）"
	case http.StatusTooManyRequests:
		base = "请求过于频繁或账户额度不足，请稍后重试（HTTP 429）"
	default:
		if statusCode >= 500 {
			base = fmt.Sprintf("AI 服务端暂时不可用（HTTP %d）", statusCode)
		} else {
			base = fmt.Sprintf("AI 请求失败（HTTP %d）", statusCode)
		}
	}
	if detail != "" {
		return fmt.Errorf("%s: %s", base, detail)
	}
	return errors.New(base)
}

func extractAPIErrorMessage(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	var env apiErrorEnvelope
	if json.Unmarshal(body, &env) == nil {
		if env.Error != nil && strings.TrimSpace(env.Error.Message) != "" {
			return truncateRunes(strings.TrimSpace(env.Error.Message), 240)
		}
		if strings.TrimSpace(env.Message) != "" {
			return truncateRunes(strings.TrimSpace(env.Message), 240)
		}
	}
	// 非 JSON 响应体（如网关 HTML 错误页）仅摘取单行简短内容
	firstLine := strings.SplitN(trimmed, "\n", 2)[0]
	return truncateRunes(strings.TrimSpace(firstLine), 200)
}

// parseSummaryContent 解析模型返回的摘要 JSON，兼容 Markdown 代码块包裹并在格式异常时优雅降级。
func parseSummaryContent(raw string) *SummaryResult {
	return parseSummaryContentWithLimit(raw, maxSummaryPoints)
}

func parseSummaryContentWithLimit(raw string, maxPoints int) *SummaryResult {
	if maxPoints <= 0 {
		maxPoints = maxSummaryPoints
	}
	cleaned := stripMarkdownCodeFence(raw)
	if obj := extractJSONObject(cleaned); obj != "" {
		var parsed struct {
			Points  []string `json:"points"`
			Replies []string `json:"replies"`
		}
		if err := json.Unmarshal([]byte(obj), &parsed); err == nil {
			points := normalizeLines(parsed.Points, maxPoints)
			replies := normalizeLines(parsed.Replies, maxSummaryReplies)
			if len(points) > 0 {
				return &SummaryResult{
					Points:  points,
					Replies: replies,
				}
			}
		}
	}

	// 降级路径：JSON 解析失败时按行切分，保障摘要功能稳定可用
	lines := strings.Split(cleaned, "\n")
	var fallbackPoints []string
	for _, line := range lines {
		item := cleanListPrefix(line)
		if item == "" {
			continue
		}
		fallbackPoints = append(fallbackPoints, item)
		if len(fallbackPoints) >= maxPoints {
			break
		}
	}
	return &SummaryResult{
		Points:  fallbackPoints,
		Replies: []string{},
	}
}

func stripMarkdownCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	// 去除首行 ``` 或 ```json
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		trimmed = trimmed[idx+1:]
	} else {
		return ""
	}
	trimmed = strings.TrimSpace(trimmed)
	if strings.HasSuffix(trimmed, "```") {
		trimmed = strings.TrimSpace(strings.TrimSuffix(trimmed, "```"))
	}
	return trimmed
}

func extractJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return ""
	}
	return strings.TrimSpace(s[start : end+1])
}

func normalizeLines(items []string, limit int) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		s := strings.TrimSpace(item)
		if s == "" {
			continue
		}
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func cleanListPrefix(line string) string {
	s := strings.TrimSpace(line)
	if s == "" {
		return ""
	}
	// 去除常见 Markdown 项目符号或数字序号
	for _, prefix := range []string{"- ", "* ", "• ", "· "} {
		if strings.HasPrefix(s, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(s, prefix))
		}
	}
	if len(s) >= 2 && s[0] >= '1' && s[0] <= '9' {
		rest := s[1:]
		for _, sep := range []string{". ", "、", ") ", "）"} {
			if strings.HasPrefix(rest, sep) {
				return strings.TrimSpace(strings.TrimPrefix(rest, sep))
			}
		}
	}
	return s
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
