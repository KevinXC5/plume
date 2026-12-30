package control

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
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/KevinXC5/plume/internal/mail"
)

// Client 通过读取 plume.run.json 连接正在运行的 Plume 主进程本地控制服务。
type Client struct {
	baseURL string
	token   string
	mode    string
	httpCli *http.Client
}

// Discover 查找并连接运行中的 Plume 实例；若 CLI 未开启或 Plume 未运行则返回清晰提示。
func Discover(runFile, dataDir string) (*Client, error) {
	rtPath := strings.TrimSpace(runFile)
	if rtPath == "" {
		rtPath = DefaultRuntimeFilePath(dataDir)
	}
	info, err := readRuntimeFile(rtPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("未检测到运行中的 Plume 本地控制服务（%s 不存在）；请先启动 Plume 并在「设置 → AI 助手」开启本地 CLI 访问", rtPath)
		}
		return nil, fmt.Errorf("读取 Plume 运行时信息失败 (%s): %w", rtPath, err)
	}
	if strings.TrimSpace(info.Addr) == "" || strings.TrimSpace(info.Token) == "" {
		return nil, fmt.Errorf("Plume 运行时信息无效 (%s)", rtPath)
	}
	addr := strings.TrimSpace(info.Addr)
	host, port, herr := net.SplitHostPort(addr)
	if herr != nil || port == "" {
		return nil, fmt.Errorf("Plume 运行时监听地址格式无效 (%s)", rtPath)
	}
	cleanHost := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	ip := net.ParseIP(cleanHost)
	if cleanHost != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("拒绝连接非本机回环地址的 Plume 控制服务: %s", addr)
	}
	tr := &http.Transport{
		Proxy: nil,
	}
	return &Client{
		baseURL: "http://" + addr,
		token:   info.Token,
		mode:    info.Mode,
		httpCli: &http.Client{
			// 单次请求超时由调用方传入的 ctx 精确控制，避免长耗时全量同步被固定短超时截断。
			Timeout:   0,
			Transport: tr,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return errors.New("本地控制服务不允许 HTTP 重定向")
			},
		},
	}, nil
}

func readRuntimeFile(path string) (RuntimeInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RuntimeInfo{}, err
	}
	var info RuntimeInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return RuntimeInfo{}, err
	}
	return info, nil
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+endpoint, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpCli.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("无法连接 Plume 本地控制服务（可能已关闭或退出）: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(respBytes, &errBody) == nil && strings.TrimSpace(errBody.Error) != "" {
			return errors.New(errBody.Error)
		}
		return fmt.Errorf("Plume 返回错误 (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("解析 Plume 响应失败: %w", err)
		}
	}
	return nil
}

func (c *Client) Status(ctx context.Context) (StatusResponse, error) {
	var out StatusResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/status", nil, &out)
	return out, err
}

func (c *Client) Accounts(ctx context.Context) ([]AccountItem, error) {
	var out []AccountItem
	err := c.doJSON(ctx, http.MethodGet, "/v1/accounts", nil, &out)
	return out, err
}

func (c *Client) Folders(ctx context.Context, account string) ([]FolderItem, error) {
	ep := "/v1/folders"
	if strings.TrimSpace(account) != "" {
		ep += "?account=" + url.QueryEscape(strings.TrimSpace(account))
	}
	var out []FolderItem
	err := c.doJSON(ctx, http.MethodGet, ep, nil, &out)
	return out, err
}

func (c *Client) Sync(ctx context.Context, req SyncRequest) (SyncResponse, error) {
	var out SyncResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/sync", req, &out)
	return out, err
}

func (c *Client) ListMessages(ctx context.Context, q ListMessagesQuery) (MessageListResponse, error) {
	vals := url.Values{}
	if q.Account != "" {
		vals.Set("account", q.Account)
	}
	if q.Folder != "" {
		vals.Set("folder", q.Folder)
	}
	if q.Unread != nil {
		vals.Set("unread", strconv.FormatBool(*q.Unread))
	}
	if q.Starred != nil {
		vals.Set("starred", strconv.FormatBool(*q.Starred))
	}
	if q.From != "" {
		vals.Set("from", q.From)
	}
	if q.Since != "" {
		vals.Set("since", q.Since)
	}
	if q.Before != "" {
		vals.Set("before", q.Before)
	}
	if q.Offset > 0 {
		vals.Set("offset", strconv.Itoa(q.Offset))
	}
	if q.Limit > 0 {
		vals.Set("limit", strconv.Itoa(q.Limit))
	}
	ep := "/v1/messages"
	if encoded := vals.Encode(); encoded != "" {
		ep += "?" + encoded
	}
	var out MessageListResponse
	err := c.doJSON(ctx, http.MethodGet, ep, nil, &out)
	return out, err
}

func (c *Client) SearchMessages(ctx context.Context, q SearchMessagesQuery) (MessageListResponse, error) {
	vals := url.Values{}
	vals.Set("q", q.Query)
	if q.Account != "" {
		vals.Set("account", q.Account)
	}
	if q.Folder != "" {
		vals.Set("folder", q.Folder)
	}
	if q.Field != "" {
		vals.Set("field", q.Field)
	}
	if q.Remote {
		vals.Set("remote", "true")
	}
	if q.Limit > 0 {
		vals.Set("limit", strconv.Itoa(q.Limit))
	}
	var out MessageListResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/search?"+vals.Encode(), nil, &out)
	return out, err
}

func (c *Client) ShowMessage(ctx context.Context, id string, maxChars int, fetchRemote bool) (MessageDetail, error) {
	vals := url.Values{}
	vals.Set("id", id)
	if maxChars > 0 {
		vals.Set("maxChars", strconv.Itoa(maxChars))
	}
	if fetchRemote {
		vals.Set("fetchRemote", "true")
	}
	var out MessageDetail
	err := c.doJSON(ctx, http.MethodGet, "/v1/messages/show?"+vals.Encode(), nil, &out)
	return out, err
}

func (c *Client) ListRules(ctx context.Context, account string) ([]mail.AutoMoveRule, error) {
	ep := "/v1/rules"
	if strings.TrimSpace(account) != "" {
		ep += "?account=" + url.QueryEscape(strings.TrimSpace(account))
	}
	var out []mail.AutoMoveRule
	err := c.doJSON(ctx, http.MethodGet, ep, nil, &out)
	return out, err
}

func (c *Client) CreateFolder(ctx context.Context, req CreateFolderRequest) (FolderItem, error) {
	var out FolderItem
	err := c.doJSON(ctx, http.MethodPost, "/v1/folders/create", req, &out)
	return out, err
}

func (c *Client) RenameFolder(ctx context.Context, req RenameFolderRequest) (FolderItem, error) {
	var out FolderItem
	err := c.doJSON(ctx, http.MethodPost, "/v1/folders/rename", req, &out)
	return out, err
}

func (c *Client) MoveMessages(ctx context.Context, req MoveMessagesRequest) (ActionResult, error) {
	var out ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/v1/messages/move", req, &out)
	return out, err
}

func (c *Client) ArchiveMessages(ctx context.Context, req ArchiveMessagesRequest) (ActionResult, error) {
	var out ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/v1/messages/archive", req, &out)
	return out, err
}

func (c *Client) MarkMessages(ctx context.Context, req MarkMessagesRequest) (ActionResult, error) {
	var out ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/v1/messages/mark", req, &out)
	return out, err
}

func (c *Client) TrashMessages(ctx context.Context, req TrashMessagesRequest) (ActionResult, error) {
	var out ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/v1/messages/trash", req, &out)
	return out, err
}

func (c *Client) RestoreMessages(ctx context.Context, req RestoreMessagesRequest) (ActionResult, error) {
	var out ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/v1/messages/restore", req, &out)
	return out, err
}

func (c *Client) AddRule(ctx context.Context, req AddRuleRequest) (AddRuleResponse, error) {
	var out AddRuleResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/rules/add", req, &out)
	return out, err
}

func (c *Client) ToggleRule(ctx context.Context, id string, enabled bool) error {
	return c.doJSON(ctx, http.MethodPost, "/v1/rules/toggle", ToggleRuleRequest{ID: id, Enabled: enabled}, nil)
}

func (c *Client) ApplyRule(ctx context.Context, id string) (ApplyRuleResponse, error) {
	var out ApplyRuleResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/rules/apply", RuleIDRequest{ID: id}, &out)
	return out, err
}

func (c *Client) DeleteRule(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodPost, "/v1/rules/delete", RuleIDRequest{ID: id}, nil)
}

// WaitReady 供测试或内部快速探测服务可用性。
func (c *Client) WaitReady(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, err := c.Status(ctx)
	return err
}
