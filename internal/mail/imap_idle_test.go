package mail

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestShouldUseNoopPolling(t *testing.T) {
	idleCaps := imap.CapSet{
		imap.CapIMAP4rev1: {},
		imap.CapIdle:      {},
	}
	noIdleCaps := imap.CapSet{
		imap.CapIMAP4rev1: {},
	}

	cases := []struct {
		name string
		acct AccountConfig
		caps imap.CapSet
		want bool
	}{
		{
			name: "QQ 邮箱即使声明 IDLE 也走轻量 NOOP 探查",
			acct: AccountConfig{Provider: ProviderQQ, IMAPHost: "imap.qq.com"},
			caps: idleCaps,
			want: true,
		},
		{
			name: "自定义 IMAP 但连接腾讯企业邮域名也走轻量 NOOP 探查",
			acct: AccountConfig{Provider: ProviderIMAP, IMAPHost: "IMAP.EXMAIL.QQ.COM"},
			caps: idleCaps,
			want: true,
		},
		{
			name: "163 邮箱未声明 IDLE 走轻量 NOOP 探查",
			acct: AccountConfig{Provider: Provider163, IMAPHost: "imap.163.com"},
			caps: noIdleCaps,
			want: true,
		},
		{
			name: "iCloud 声明 IDLE 保持真 IDLE 实时推送",
			acct: AccountConfig{Provider: ProviderICloud, IMAPHost: "imap.mail.me.com"},
			caps: idleCaps,
			want: false,
		},
		{
			name: "Gmail 声明 IDLE 保持真 IDLE 实时推送",
			acct: AccountConfig{Provider: ProviderGmail, IMAPHost: "imap.gmail.com"},
			caps: idleCaps,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldUseNoopPolling(tc.acct, tc.caps); got != tc.want {
				t.Fatalf("shouldUseNoopPolling(%+v) = %v, want %v", tc.acct, got, tc.want)
			}
		})
	}
}
