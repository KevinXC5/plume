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
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/netproxy"
)

const (
	maxBodyRunes         = 6000
	maxErrorBodyBytes    = 8 * 1024
	maxResponseBodyBytes = 2 * 1024 * 1024
	maxSummaryPoints     = 3
	maxSummaryReplies    = 3
)

// ProviderPreset 描述内置 OpenAI 兼容模型服务商预设。
type ProviderPreset struct {
	ID             string
	Name           string
	BaseURL        string
	DefaultModel   string
	PlaceholderKey string
}

// AllPresets 列出内置支持的模型服务商预设。
var AllPresets = []ProviderPreset{
	{
		ID:             "deepseek",
		Name:           "DeepSeek",
		BaseURL:        "https://api.deepseek.com/v1",
		DefaultModel:   "deepseek-chat",
		PlaceholderKey: "sk-...",
	},
	{
		ID:             "openai",
		Name:           "OpenAI",
		BaseURL:        "https://api.openai.com/v1",
		DefaultModel:   "gpt-4o-mini",
		PlaceholderKey: "sk-...",
	},
	{
		ID:             "qwen",
		Name:           "通义千问",
		BaseURL:        "https://dashscope.aliyuncs.com/compatible-mode/v1",
		DefaultModel:   "qwen-plus",
		PlaceholderKey: "sk-...",
	},
	{
		ID:             "zhipu",
		Name:           "智谱 GLM",
		BaseURL:        "https://open.bigmodel.cn/api/paas/v4",
		DefaultModel:   "glm-4-flash",
		PlaceholderKey: "请输入智谱 API Key",
	},
	{
		ID:             "openrouter",
		Name:           "OpenRouter",
		BaseURL:        "https://openrouter.ai/api/v1",
		DefaultModel:   "openai/gpt-4o-mini",
		PlaceholderKey: "sk-or-v1-...",
	},
	{
		ID:             "custom",
		Name:           "自定义 OpenAI 兼容",
		BaseURL:        "",
		DefaultModel:   "",
		PlaceholderKey: "本地 Ollama 可留空",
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
	Provider string
	BaseURL  string
	Model    string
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

type apiErrorEnvelope struct {
	Error   *apiErrorBody `json:"error,omitempty"`
	Message string        `json:"message,omitempty"`
}

type apiErrorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

// TestConnection 校验配置并向 OpenAI 兼容接口发送极简请求测试连通性。
func TestConnection(ctx context.Context, cfg Config, apiKey string) error {
	endpoint, model, key, err := resolveAndValidate(cfg, apiKey)
	if err != nil {
		return err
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
	_, err = doChatCompletion(ctx, endpoint, key, reqPayload, 20*time.Second)
	return err
}

// SummarizeEmail 对邮件内容生成简体中文摘要要点与建议回复。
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

	systemPrompt := `你是专业高效的中文邮件助手。请阅读用户提供的邮件，提炼核心信息并给出可选的简短回复建议。
你必须严格输出一个合法 JSON 对象，格式如下：
{"points":["要点1","要点2","要点3"],"replies":["简短回复1","简短回复2"]}

要求：
1. 全部使用简体中文输出。
2. points 为 1 到 3 条简明扼要的核心要点，不超过 3 条，每条直击重点。
3. replies 为 0 到 2 条可直接发送的礼貌、简短回复草稿。
4. 如果邮件属于系统通知、验证码、账单、物流提醒、订阅推送或营销推广等无需人工回复的邮件，replies 必须返回空数组 []。
5. 只输出纯 JSON 对象本身，不要包含 Markdown 代码块或任何额外解释文字。`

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

	temp := 0.2
	reqPayload := chatCompletionRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userBuilder.String()},
		},
		MaxTokens:   512,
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

	result := parseSummaryContent(content)
	if strings.TrimSpace(resp.Model) != "" {
		result.Model = strings.TrimSpace(resp.Model)
	} else {
		result.Model = model
	}
	return result, nil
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
	if key == "" && !isLoopbackURL(endpoint) {
		return "", "", "", errors.New("请填写 API Key")
	}
	return endpoint, model, key, nil
}

func buildChatCompletionsURL(baseURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("API Base URL 格式无效，请填写完整的 http(s) 地址")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("API Base URL 必须以 http:// 或 https:// 开头")
	}
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/chat/completions") {
		return trimmed, nil
	}
	return trimmed + "/chat/completions", nil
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
	cleaned := stripMarkdownCodeFence(raw)
	if obj := extractJSONObject(cleaned); obj != "" {
		var parsed struct {
			Points  []string `json:"points"`
			Replies []string `json:"replies"`
		}
		if err := json.Unmarshal([]byte(obj), &parsed); err == nil {
			points := normalizeLines(parsed.Points, maxSummaryPoints)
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
		if len(fallbackPoints) >= maxSummaryPoints {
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
