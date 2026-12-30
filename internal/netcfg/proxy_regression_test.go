package netcfg

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestStripAddressCredentialsAndNoProxyRespect(t *testing.T) {
	// 无协议头带凭据的畸形代理地址也必须剥离明文密码
	if got := StripAddressCredentials("alice:SuperSecret@127.0.0.1"); strings.Contains(got, "SuperSecret") || got != "127.0.0.1" {
		t.Fatalf("StripAddressCredentials 漏剥离无协议头凭据: got=%q", got)
	}

	// NO_PROXY 命中的内网地址必须直连，不得强制落回环境代理
	t.Setenv("ALL_PROXY", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "corp.internal,10.0.0.0/8")
	if u := ResolveSystemProxyURL("mail.corp.internal", 993); u != nil {
		t.Fatalf("命中 NO_PROXY 的域名应直连，实际返回=%v", u)
	}
	if u := ResolveSystemProxyURL("10.1.2.3", 993); u != nil {
		t.Fatalf("命中 NO_PROXY CIDR 的内网 IP 应直连，实际返回=%v", u)
	}
}

func TestDialHTTPConnectUsesTLSForHTTPSProxy(t *testing.T) {
	// 验证 https:// 代理实际发起了 TLS ClientHello（首字节 0x16），绝不以明文发送 CONNECT 与 Proxy-Authorization
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	firstByteCh := make(chan byte, 1)
	go func() {
		rawConn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer rawConn.Close()
		var peek [1]byte
		if _, rerr := io.ReadFull(rawConn, peek[:]); rerr != nil {
			return
		}
		firstByteCh <- peek[0]
		// 仅验证收到了 TLS ClientHello（而非明文 CONNECT），随后直接关闭即可
		_ = cert
		_ = bufio.NewReader(rawConn)
		_ = base64.StdEncoding
		_ = http.MethodConnect
	}()

	proxyURL, _ := url.Parse("https://user:TopSecretPass@" + ln.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = DialThroughProxy(ctx, proxyURL, "imap.example.com:993")

	select {
	case b := <-firstByteCh:
		if b != 0x16 {
			t.Fatalf("https:// 代理首个发送字节应为 TLS ClientHello (0x16)，实际=0x%02x（可能发生了明文 CONNECT 泄露）", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到代理连接数据")
	}
}
