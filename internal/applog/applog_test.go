package applog

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSanitizeCoversAllSecretPatterns(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{
			name:   "Bearer 含 Base64 符号",
			input:  "Authorization: Bearer abcDEF123+/==xyz987",
			secret: "abcDEF123+/==xyz987",
		},
		{
			name:   "Basic 与 Proxy-Authorization",
			input:  "Proxy-Authorization: Basic dXNlcjpwYXNzMTIzNA==",
			secret: "dXNlcjpwYXNzMTIzNA==",
		},
		{
			name:   "URL 内嵌账密",
			input:  "dial socks5://alice:MySuperSecret@127.0.0.1:7890",
			secret: "MySuperSecret",
		},
		{
			name:   "HTTP/HTTPS/SOCKS5H 大写与空用户名代理 URL 账密",
			input:  "HTTP://user1:HttpProxyPwd99@127.0.0.1:7890 and SOCKS5H://:OnlyPass88@127.0.0.1:7891",
			secret: "HttpProxyPwd99",
		},
		{
			name:   "SOCKS5H 空用户名代理密码",
			input:  "SOCKS5H://:OnlyPass88@127.0.0.1:7891",
			secret: "OnlyPass88",
		},
		{
			name:   "JSON proxyPassword 字段",
			input:  `{"proxyPassword":"ProxyJsonSecret777","proxy_password":"ProxySnake666"}`,
			secret: "ProxyJsonSecret777",
		},
		{
			name:   "JSON api_key 与 apiKey",
			input:  `{"api_key":"secret-key-999","apiKey":"another-secret-888"}`,
			secret: "secret-key-999",
		},
		{
			name:   "独立 sk- 令牌",
			input:  "failed with key sk-proj-1234567890abcdefghij",
			secret: "sk-proj-1234567890abcdefghij",
		},
		{
			name:   "IMAP/SMTP LOGIN 与 AUTH PLAIN",
			input:  "C: LOGIN user@example.com TopSecretPwd123\r\nC: AUTH PLAIN AGFsaWNlAHNlY3JldA==",
			secret: "TopSecretPwd123",
		},
		{
			name:   "IMAP/SMTP XOAUTH2 认证串",
			input:  "C: A01 AUTHENTICATE XOAUTH2 dXNlcj1hbGljZUBvdXRsb29rLmNvbQFhdXRoPUJlYXJlciBzZWNyZXQtdG9rZW4tOTk5AQE=\r\nC: AUTH XOAUTH2 dXNlcj1ib2JAb3V0bG9vay5jb20BYXV0aD1CZWFyZXIgc210cC10b2tlbi04ODgBAQ==",
			secret: "dXNlcj1hbGljZUBvdXRsb29rLmNvbQFhdXRoPUJlYXJlciBzZWNyZXQtdG9rZW4tOTk5AQE=",
		},
		{
			name:   "JSON id_token 与 code_verifier",
			input:  `{"id_token":"eyJhbGciOiJSUzI1NiJ9.secret-jwt.sig","code_verifier":"pkce-verifier-secret-123456"}`,
			secret: "pkce-verifier-secret-123456",
		},
		{
			name:   "表单编码 refresh_token 与 code_verifier",
			input:  "grant_type=refresh_token&refresh_token=M.C512_SECRET_REFRESH&code_verifier=PKCE_VERIFIER_SECRET",
			secret: "M.C512_SECRET_REFRESH",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Sanitize(tc.input)
			if strings.Contains(out, tc.secret) {
				t.Fatalf("Sanitize 未脱敏敏感凭据 %q: out=%q", tc.secret, out)
			}
		})
	}
}

func TestLoggerInitDirectoryPermissions(t *testing.T) {
	logDir := filepath.Join(t.TempDir(), "logs")
	logFile := filepath.Join(logDir, "plume.log")
	l, err := Init(Options{FilePath: logFile})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer Close()

	_, _ = l.Write([]byte("Authorization: Bearer sk-secret-token-1234567890\n"))
	_ = l.Close()

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log failed: %v", err)
	}
	if strings.Contains(string(raw), "sk-secret-token-1234567890") {
		t.Fatalf("日志文件仍包含未脱敏令牌: %q", string(raw))
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(logDir); err == nil && st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("日志目录权限应仅当前用户可读写 (0700)，实际 %o", st.Mode().Perm())
		}
	}
}
