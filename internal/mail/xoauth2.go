package mail

import (
	"errors"
	"net/smtp"
	"slices"
	"strings"

	"github.com/emersion/go-sasl"
)

const saslMechXOAuth2 = "XOAUTH2"

// buildXOAuth2InitialResponse 按 RFC/微软 Exchange Online 规范构造 XOAUTH2 初始响应载荷：
// "user=<username>\x01auth=Bearer <access_token>\x01\x01"
func buildXOAuth2InitialResponse(username, accessToken string) []byte {
	return []byte("user=" + username + "\x01auth=Bearer " + accessToken + "\x01\x01")
}

// xoauth2SASLClient 实现 go-imap/v2 使用的 SASL XOAUTH2 客户端。
type xoauth2SASLClient struct {
	username    string
	accessToken string
	lastErrMsg  string
}

func newXOAuth2SASLClient(username, accessToken string) sasl.Client {
	return &xoauth2SASLClient{
		username:    strings.TrimSpace(username),
		accessToken: strings.TrimSpace(accessToken),
	}
}

func (c *xoauth2SASLClient) Start() (string, []byte, error) {
	if c.username == "" {
		return "", nil, errors.New("XOAUTH2 缺少邮箱用户名")
	}
	if c.accessToken == "" {
		return "", nil, errors.New("XOAUTH2 缺少访问令牌")
	}
	return saslMechXOAuth2, buildXOAuth2InitialResponse(c.username, c.accessToken), nil
}

// Next 按 XOAUTH2 规范处理服务端失败质询：回复空行让服务器返回正式 NO/BAD 错误，避免连接挂起。
func (c *xoauth2SASLClient) Next(challenge []byte) ([]byte, error) {
	if len(challenge) > 0 {
		c.lastErrMsg = strings.TrimSpace(string(challenge))
	}
	return []byte{}, nil
}

// xoauth2SMTPAuth 实现标准库 net/smtp 的 XOAUTH2 认证器，仅允许在已加密 TLS 连接上发送 Bearer 令牌。
type xoauth2SMTPAuth struct {
	host        string
	username    string
	accessToken string
}

func newXOAuth2SMTPAuth(host, username, accessToken string) smtp.Auth {
	return &xoauth2SMTPAuth{
		host:        strings.TrimSpace(host),
		username:    strings.TrimSpace(username),
		accessToken: strings.TrimSpace(accessToken),
	}
}

func (a *xoauth2SMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if server == nil {
		return "", nil, errors.New("SMTP 服务器信息为空")
	}
	if !server.TLS {
		return "", nil, errors.New("拒绝在未加密的 SMTP 连接上发送 OAuth2 令牌")
	}
	if a.host != "" && server.Name != "" && !strings.EqualFold(server.Name, a.host) {
		return "", nil, errors.New("SMTP 服务器主机名不匹配")
	}
	if len(server.Auth) > 0 && !slices.ContainsFunc(server.Auth, func(m string) bool {
		return strings.EqualFold(m, saslMechXOAuth2)
	}) {
		return "", nil, errors.New("SMTP 服务器未声明支持 AUTH XOAUTH2")
	}
	if a.username == "" {
		return "", nil, errors.New("XOAUTH2 缺少邮箱用户名")
	}
	if a.accessToken == "" {
		return "", nil, errors.New("XOAUTH2 缺少访问令牌")
	}
	return saslMechXOAuth2, buildXOAuth2InitialResponse(a.username, a.accessToken), nil
}

// Next 按 XOAUTH2 协议在服务端返回错误质询时回送空响应以结束认证握手，交由服务端返回清晰错误码。
func (a *xoauth2SMTPAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return []byte{}, nil
	}
	return nil, nil
}
