package mail

import "testing"

func TestExtractVerificationCode(t *testing.T) {
	cases := []struct {
		name     string
		subject  string
		bodyText string
		bodyHTML string
		snippet  string
		want     string
	}{
		{
			name:     "中文标准冒号验证码",
			subject:  "验证码测试",
			bodyText: "验证码：453678",
			want:     "453678",
		},
		{
			name:     "中文正文带有效期不误提取分钟数",
			subject:  "登录安全提醒",
			bodyText: "您好，您的登录验证码为 839201，5 分钟内有效，请勿泄露给他人。",
			want:     "839201",
		},
		{
			name:     "中文前置方括号验证码",
			subject:  "【Plume】安全验证",
			bodyText: "【904182】是您的邮箱验证码，有效期 10 分钟。",
			want:     "904182",
		},
		{
			name:     "仅主题包含验证码",
			subject:  "您的验证码为 618204 - 登录确认",
			bodyText: "",
			want:     "618204",
		},
		{
			name:     "忽略发件人QQ邮箱与时间数字",
			subject:  "验证码测试",
			bodyText: "发件人 842869737@qq.com 于 2026-12-26 10:31 发送。本次验证码：453678",
			want:     "453678",
		},
		{
			name:     "英文 GitHub 独立成行 6 位数字",
			subject:  "[GitHub] Please verify your device",
			bodyText: "A sign in attempt requires further verification.\n\nVerification code:\n\n741920\n\nIf you did not attempt to sign in, please ignore this email.",
			want:     "741920",
		},
		{
			name:     "英文分组数字自动去空格",
			subject:  "Apple Account Verification",
			bodyText: "Enter this verification code to continue:\n\n382 914\n\nThis code expires in 15 minutes.",
			want:     "382914",
		},
		{
			name:     "英文连字符分组数字自动去连字符",
			subject:  "Your OpenAI login code",
			bodyText: "Your one-time code is 492-817. Do not share it.",
			want:     "492817",
		},
		{
			name:     "HTML 正文纯表格卡片提取",
			subject:  "Verify your email",
			bodyHTML: `<html><head><style>.box{color:#123456;font-size:24px}</style></head><body><p>Use this verification code to sign in:</p><div class="box"><strong>582910</strong></div><p>Valid for 10 minutes.</p></body></html>`,
			want:     "582910",
		},
		{
			name:     "大写字母数字混合 Steam 风格验证码",
			subject:  "Steam Guard 访问代码",
			bodyText: "您的登录安全码如下：\n\nK8M2P9\n\n如果不是您本人操作，请立即修改密码。",
			want:     "K8M2P9",
		},
		{
			name:     "4位数字验证码紧贴关键词允许年份数字",
			subject:  "安全验证",
			bodyText: "您的验证码：2026，请在 5 分钟内输入。",
			want:     "2026",
		},
		{
			name:     "8位纯数字验证码",
			subject:  "Microsoft account security code",
			bodyText: "Security code: 91827364\nPlease use this code to verify your account.",
			want:     "91827364",
		},
		{
			name:     "从摘要兜底提取",
			subject:  "账号登录提醒",
			snippet:  "本次动态验证码：772819，3 分钟内有效。",
			want:     "772819",
		},
		{
			name:     "排除普通账单邮件中的金额与日期",
			subject:  "3 月云服务账单通知",
			bodyText: "您于 2026-12-26 产生账单金额 ¥1288.00，订单号 893201，请在 2026 年 12 月 31 日前完成支付。",
			want:     "",
		},
		{
			name:     "排除优惠码和促销邮件",
			subject:  "限时福利！使用优惠码立减 50%",
			bodyText: "结账时输入 Promo code: SAVE2026 或 优惠码：888666 即可立减。",
			want:     "",
		},
		{
			name:     "排除发票代码与税号",
			subject:  "电子发票开具通知",
			bodyText: "发票代码：14400190，发票号码：88291023，开票日期 2026-12-26，金额 5200 元。",
			want:     "",
		},
		{
			name:     "排除仅含时间与技术词的普通验证提醒",
			subject:  "您的邮箱验证已成功",
			bodyText: "您的账号于 2026-12-26 10:30 通过 OAuth2 和 TLS13 完成身份校验，采用 UTF8 与 SHA256 加密。",
			want:     "",
		},
		{
			name:     "排除快递取件码",
			subject:  "包裹已到达驿站",
			bodyText: "您的快递已入库，取件码：458912，请及时领取。",
			want:     "",
		},
		{
			name:     "排除邮件正文仅有网址参数数字",
			subject:  "请验证您的邮箱",
			bodyText: "点击链接完成验证：https://example.com/verify?code=998877&uid=123456",
			want:     "",
		},
		{
			name:     "排除普通英文单词误判",
			subject:  "Verification code expired",
			bodyText: "Your verification code has expired. Please request another email from security team.",
			want:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractVerificationCode(tc.subject, tc.bodyText, tc.bodyHTML, tc.snippet)
			if got != tc.want {
				t.Fatalf("ExtractVerificationCode() = %q, want %q", got, tc.want)
			}
		})
	}
}
