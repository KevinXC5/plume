package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/KevinXC5/plume/internal/control"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
	"github.com/KevinXC5/plume/internal/version"
)

func runCLI(args []string) error {
	return runCLIWithIO(args, os.Stdin, os.Stdout, os.Stderr)
}

func runCLIWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var (
		jsonOut  bool
		runFile  string
		dataDir  string
		filtered []string
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			jsonOut = true
		case args[i] == "--run-file":
			if i+1 >= len(args) {
				return errors.New("--run-file 缺少路径参数")
			}
			runFile = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--run-file="):
			runFile = strings.TrimPrefix(args[i], "--run-file=")
		case args[i] == "--data-dir" || args[i] == "-data-dir":
			if i+1 >= len(args) {
				return errors.New("--data-dir 缺少目录参数")
			}
			dataDir = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--data-dir="):
			dataDir = strings.TrimPrefix(args[i], "--data-dir=")
		case strings.HasPrefix(args[i], "-data-dir="):
			dataDir = strings.TrimPrefix(args[i], "-data-dir=")
		default:
			filtered = append(filtered, args[i])
		}
	}
	if len(filtered) == 0 {
		printRootHelp(stdout)
		return nil
	}

	cmd := strings.ToLower(filtered[0])
	rest := filtered[1:]

	switch cmd {
	case "help", "-h", "--help":
		if len(rest) > 0 {
			return printCommandHelp(stdout, rest[0])
		}
		printRootHelp(stdout)
		return nil
	case "version", "-v", "--version":
		if hasHelpFlag(rest) {
			return printCommandHelp(stdout, "version")
		}
		if jsonOut {
			return writeJSONOut(stdout, map[string]string{
				"version":   version.Version,
				"commit":    version.Commit,
				"buildDate": version.BuildDate,
			})
		}
		fmt.Fprintf(stdout, "plume %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildDate)
		return nil
	}

	if hasHelpFlag(rest) {
		return printCommandHelp(stdout, cmd)
	}

	cli, err := control.Discover(runFile, dataDir)
	if err != nil {
		return err
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 普通命令默认 60 秒超时；sync 命令可能同步数千封历史邮件，直接跟随进程中断信号不设短超时。
	ctx := sigCtx
	var cancel context.CancelFunc
	if cmd != "sync" {
		ctx, cancel = context.WithTimeout(sigCtx, 60*time.Second)
		defer cancel()
	}

	switch cmd {
	case "status":
		st, err := cli.Status(ctx)
		if err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, st)
		}
		fmt.Fprintf(stdout, "状态: 运行中 (PID %d, 版本 %s)\n", st.PID, st.Version)
		fmt.Fprintf(stdout, "权限档位: %s\n", modeDisplayLabel(st.Mode))
		fmt.Fprintf(stdout, "监听地址: %s\n", st.Addr)
		fmt.Fprintf(stdout, "已接入账号: %d · 本地缓存邮件: %d · 自动规则: %d\n", st.AccountCount, st.CachedMessages, st.RuleCount)
		return nil

	case "accounts":
		items, err := cli.Accounts(ctx)
		if err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, items)
		}
		return printAccountsTable(stdout, items)

	case "folders":
		return cmdFolders(ctx, cli, rest, jsonOut, stdout)

	case "sync":
		return cmdSync(ctx, cli, rest, jsonOut, stdout, stderr)

	case "list", "ls":
		return cmdListMessages(ctx, cli, rest, jsonOut, stdout)

	case "search":
		return cmdSearchMessages(ctx, cli, rest, jsonOut, stdout)

	case "show", "read":
		return cmdShowMessage(ctx, cli, rest, jsonOut, stdout)

	case "folder":
		return cmdFolderManage(ctx, cli, rest, jsonOut, stdout)

	case "move", "mv":
		return cmdMoveMessages(ctx, cli, rest, jsonOut, stdin, stdout)

	case "archive":
		return cmdArchiveMessages(ctx, cli, rest, jsonOut, stdin, stdout)

	case "mark":
		return cmdMarkMessages(ctx, cli, rest, jsonOut, stdin, stdout)

	case "trash":
		return cmdTrashMessages(ctx, cli, rest, jsonOut, stdin, stdout)

	case "restore":
		return cmdRestoreMessages(ctx, cli, rest, jsonOut, stdin, stdout)

	case "rules", "rule":
		return cmdRules(ctx, cli, rest, jsonOut, stdout)

	default:
		return fmt.Errorf("未知子命令 %q（运行 `plume help` 查看全部命令）", cmd)
	}
}

func cmdFolders(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	fs := newSubFlagSet("folders")
	account := fs.String("account", "", "按账号 ID 或邮箱筛选")
	if err := fs.Parse(args); err != nil {
		return err
	}
	items, err := cli.Folders(ctx, *account)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, items)
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ACCOUNT\tFOLDER_ID\tNAME\tROLE\tUNREAD\tLOADED/TOTAL\tHAS_MORE")
	for _, f := range items {
		totalStr := fmt.Sprintf("%d", f.Total)
		if f.RemoteTotal > 0 {
			totalStr = fmt.Sprintf("%d", f.RemoteTotal)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d/%s\t%v\n",
			f.AccountEmail, f.ID, f.Name, f.Role, f.Unread, f.LoadedCount, totalStr, f.HasMore)
	}
	return tw.Flush()
}

func cmdSync(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout, stderr io.Writer) error {
	fs := newSubFlagSet("sync")
	account := fs.String("account", "", "指定同步的账号 ID 或邮箱")
	folder := fs.String("folder", "", "指定同步的文件夹 ID 或名称")
	all := fs.Bool("all", false, "分页拉取目标文件夹的全部历史邮件到本地缓存")
	allFolders := fs.Bool("all-folders", false, "同步账号下全部非废纸篓/垃圾箱文件夹")
	limit := fs.Int("limit", 0, "增量同步时的单目录封数上限（10~500）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *all && !jsonOut {
		fmt.Fprintln(stderr, "正在执行全量同步（按 Ctrl+C 可随时中断，已拉取邮件将保留）…")
	}
	res, err := cli.Sync(ctx, control.SyncRequest{
		Account:    strings.TrimSpace(*account),
		Folder:     strings.TrimSpace(*folder),
		All:        *all,
		AllFolders: *allFolders,
		Limit:      *limit,
	})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	if res.Mode == "full" {
		fmt.Fprintf(stdout, "全量同步完成：目录 %d 个，已同步 %d 封（新拉 %d，复用缓存 %d）\n",
			res.FoldersSynced, res.Synced, res.Fetched, res.Reused)
	} else {
		fmt.Fprintf(stdout, "增量同步完成：目录 %d 个，拉取 %d 封\n", res.FoldersSynced, res.Synced)
	}
	for _, e := range res.Errors {
		fmt.Fprintf(stderr, "警告: %s\n", e)
	}
	return nil
}

func cmdListMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	fs := newSubFlagSet("list")
	account := fs.String("account", "", "账号 ID 或邮箱")
	folder := fs.String("folder", "", "文件夹 ID、名称或角色（如 INBOX、财务账单）")
	unread := fs.Bool("unread", false, "仅显示未读邮件")
	read := fs.Bool("read", false, "仅显示已读邮件")
	starred := fs.Bool("starred", false, "仅显示红旗邮件")
	from := fs.String("from", "", "按发件人姓名或邮箱过滤")
	since := fs.String("since", "", "起始日期（YYYY-MM-DD 或 RFC3339）")
	before := fs.String("before", "", "截止日期（YYYY-MM-DD 或 RFC3339）")
	offset := fs.Int("offset", 0, "分页偏移量")
	limit := fs.Int("limit", 50, "每页条数（1~500）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *unread && *read {
		return errors.New("--unread 与 --read 不能同时指定")
	}
	q := control.ListMessagesQuery{
		Account: strings.TrimSpace(*account),
		Folder:  strings.TrimSpace(*folder),
		From:    strings.TrimSpace(*from),
		Since:   strings.TrimSpace(*since),
		Before:  strings.TrimSpace(*before),
		Offset:  *offset,
		Limit:   *limit,
	}
	if *unread {
		b := true
		q.Unread = &b
	} else if *read {
		b := false
		q.Unread = &b
	}
	if *starred {
		b := true
		q.Starred = &b
	}
	res, err := cli.ListMessages(ctx, q)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printMessagesTable(stdout, res)
}

func cmdSearchMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	fs := newSubFlagSet("search")
	account := fs.String("account", "", "账号 ID 或邮箱")
	folder := fs.String("folder", "", "文件夹 ID 或名称")
	field := fs.String("field", "all", "检索字段: all|from|to|subject|body|attachment")
	remote := fs.Bool("remote", false, "向云端 IMAP 发起检索（默认走本地 FTS5）")
	limit := fs.Int("limit", 50, "最大返回条数（1~500）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return errors.New("用法: plume search <关键词> [--account ...] [--folder ...] [--field all|from|to|subject|body|attachment] [--remote]")
	}
	res, err := cli.SearchMessages(ctx, control.SearchMessagesQuery{
		Query:   query,
		Account: strings.TrimSpace(*account),
		Folder:  strings.TrimSpace(*folder),
		Field:   strings.TrimSpace(*field),
		Remote:  *remote,
		Limit:   *limit,
	})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printMessagesTable(stdout, res)
}

func cmdShowMessage(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	fs := newSubFlagSet("show")
	maxChars := fs.Int("max-chars", 8000, "正文最大返回字符数（默认 8000）")
	fetchRemote := fs.Bool("fetch-remote", false, "本地正文缺失或被截断时向远端补拉完整正文")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("用法: plume show <msg-id> [--max-chars 8000] [--fetch-remote]")
	}
	detail, err := cli.ShowMessage(ctx, strings.TrimSpace(fs.Arg(0)), *maxChars, *fetchRemote)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, detail)
	}
	fmt.Fprintf(stdout, "ID:      %s\n", detail.ID)
	fmt.Fprintf(stdout, "账号:    %s\n", detail.Account)
	fmt.Fprintf(stdout, "发件人:  %s <%s>\n", detail.FromName, detail.FromEmail)
	if len(detail.To) > 0 {
		fmt.Fprintf(stdout, "收件人:  %s\n", strings.Join(detail.To, ", "))
	}
	fmt.Fprintf(stdout, "时间:    %s\n", detail.Date.Local().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(stdout, "主题:    %s\n", detail.Subject)
	if len(detail.Attachments) > 0 {
		fmt.Fprintf(stdout, "附件:    %s\n", strings.Join(detail.Attachments, ", "))
	}
	fmt.Fprintln(stdout, "---")
	fmt.Fprintln(stdout, detail.BodyText)
	if detail.Truncated {
		fmt.Fprintf(stdout, "\n…（正文共 %d 字，已按 --max-chars=%d 截断）\n", detail.BodyChars, *maxChars)
	}
	return nil
}

func cmdFolderManage(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	if len(args) == 0 {
		return printCommandHelp(stdout, "folder")
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "create":
		fs := newSubFlagSet("folder create")
		account := fs.String("account", "", "目标账号 ID 或邮箱")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		name := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if name == "" {
			return errors.New("用法: plume folder create --account <id|email> <文件夹名称>")
		}
		f, err := cli.CreateFolder(ctx, control.CreateFolderRequest{
			Account: strings.TrimSpace(*account),
			Name:    name,
		})
		if err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, f)
		}
		fmt.Fprintf(stdout, "已创建文件夹: %s (id=%s, account=%s)\n", f.Name, f.ID, f.AccountEmail)
		return nil

	case "rename":
		fs := newSubFlagSet("folder rename")
		account := fs.String("account", "", "目标账号 ID 或邮箱")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return errors.New("用法: plume folder rename --account <id|email> <旧文件夹> <新名称>")
		}
		f, err := cli.RenameFolder(ctx, control.RenameFolderRequest{
			Account: strings.TrimSpace(*account),
			Folder:  strings.TrimSpace(fs.Arg(0)),
			NewName: strings.TrimSpace(fs.Arg(1)),
		})
		if err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, f)
		}
		fmt.Fprintf(stdout, "已重命名文件夹: %s (id=%s, account=%s)\n", f.Name, f.ID, f.AccountEmail)
		return nil

	default:
		return fmt.Errorf("未知 folder 子命令 %q（支持 create / rename）", sub)
	}
}

func cmdMoveMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdin io.Reader, stdout io.Writer) error {
	fs := newSubFlagSet("move")
	account := fs.String("account", "", "可选限定账号 ID 或邮箱")
	toFolder := fs.String("to", "", "目标文件夹 ID 或名称（必填）")
	useStdin := fs.Bool("stdin", false, "从标准输入按行读取邮件 ID")
	dryRun := fs.Bool("dry-run", false, "仅预演展示受影响邮件，不实际执行移动")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*toFolder) == "" {
		return errors.New("缺少 --to <目标文件夹>")
	}
	ids, err := collectMessageIDs(fs.Args(), *useStdin, stdin)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("请提供至少一个邮件 ID（位置参数或 --stdin）")
	}
	res, err := cli.MoveMessages(ctx, control.MoveMessagesRequest{
		Account:  strings.TrimSpace(*account),
		ToFolder: strings.TrimSpace(*toFolder),
		IDs:      ids,
		DryRun:   *dryRun,
	})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printActionResult(stdout, res)
}

func cmdArchiveMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdin io.Reader, stdout io.Writer) error {
	fs := newSubFlagSet("archive")
	undo := fs.Bool("undo", false, "取消归档并移回收件箱")
	useStdin := fs.Bool("stdin", false, "从标准输入按行读取邮件 ID")
	dryRun := fs.Bool("dry-run", false, "仅预演不实际执行")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ids, err := collectMessageIDs(fs.Args(), *useStdin, stdin)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("请提供至少一个邮件 ID（位置参数或 --stdin）")
	}
	res, err := cli.ArchiveMessages(ctx, control.ArchiveMessagesRequest{
		IDs:    ids,
		Undo:   *undo,
		DryRun: *dryRun,
	})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printActionResult(stdout, res)
}

func cmdMarkMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdin io.Reader, stdout io.Writer) error {
	fs := newSubFlagSet("mark")
	markRead := fs.Bool("read", false, "标记为已读")
	markUnread := fs.Bool("unread", false, "标记为未读")
	markStar := fs.Bool("star", false, "标记红旗/星标")
	markUnstar := fs.Bool("unstar", false, "取消红旗/星标")
	useStdin := fs.Bool("stdin", false, "从标准输入按行读取邮件 ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *markRead && *markUnread {
		return errors.New("--read 与 --unread 不能同时指定")
	}
	if *markStar && *markUnstar {
		return errors.New("--star 与 --unstar 不能同时指定")
	}
	req := control.MarkMessagesRequest{}
	if *markRead {
		b := true
		req.Read = &b
	} else if *markUnread {
		b := false
		req.Read = &b
	}
	if *markStar {
		b := true
		req.Starred = &b
	} else if *markUnstar {
		b := false
		req.Starred = &b
	}
	if req.Read == nil && req.Starred == nil {
		return errors.New("请至少指定 --read / --unread / --star / --unstar 之一")
	}
	ids, err := collectMessageIDs(fs.Args(), *useStdin, stdin)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("请提供至少一个邮件 ID（位置参数或 --stdin）")
	}
	req.IDs = ids
	res, err := cli.MarkMessages(ctx, req)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printActionResult(stdout, res)
}

func cmdTrashMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdin io.Reader, stdout io.Writer) error {
	fs := newSubFlagSet("trash")
	useStdin := fs.Bool("stdin", false, "从标准输入按行读取邮件 ID")
	dryRun := fs.Bool("dry-run", false, "仅预演不实际移至废纸篓")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ids, err := collectMessageIDs(fs.Args(), *useStdin, stdin)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("请提供至少一个邮件 ID（位置参数或 --stdin）")
	}
	res, err := cli.TrashMessages(ctx, control.TrashMessagesRequest{
		IDs:    ids,
		DryRun: *dryRun,
	})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printActionResult(stdout, res)
}

func cmdRestoreMessages(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdin io.Reader, stdout io.Writer) error {
	fs := newSubFlagSet("restore")
	useStdin := fs.Bool("stdin", false, "从标准输入按行读取邮件 ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ids, err := collectMessageIDs(fs.Args(), *useStdin, stdin)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("请提供至少一个邮件 ID（位置参数或 --stdin）")
	}
	res, err := cli.RestoreMessages(ctx, control.RestoreMessagesRequest{IDs: ids})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, res)
	}
	return printActionResult(stdout, res)
}

func cmdRules(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	if len(args) == 0 {
		return cmdRulesList(ctx, cli, nil, jsonOut, stdout)
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return cmdRulesList(ctx, cli, rest, jsonOut, stdout)
	case "add":
		fs := newSubFlagSet("rules add")
		account := fs.String("account", "", "目标账号 ID 或邮箱")
		sender := fs.String("sender", "", "按发件人邮箱或域名匹配（如 @invoice.example.com）")
		subject := fs.String("subject", "", "按主题包含关键词匹配")
		toFolder := fs.String("to", "", "目标文件夹 ID 或名称（必填）")
		name := fs.String("name", "", "可选自定义规则名称")
		applyNow := fs.Bool("apply", false, "保存后立即将存量匹配邮件归类移动")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		sVal := strings.TrimSpace(*sender)
		subVal := strings.TrimSpace(*subject)
		if (sVal == "" && subVal == "") || (sVal != "" && subVal != "") {
			return errors.New("请二选一提供 --sender 或 --subject 匹配条件")
		}
		if strings.TrimSpace(*toFolder) == "" {
			return errors.New("缺少 --to <目标文件夹>")
		}
		matchType := string(mail.RuleMatchSender)
		matchVal := sVal
		if subVal != "" {
			matchType = string(mail.RuleMatchSubject)
			matchVal = subVal
		}
		res, err := cli.AddRule(ctx, control.AddRuleRequest{
			Account:      strings.TrimSpace(*account),
			MatchType:    matchType,
			MatchValue:   matchVal,
			TargetFolder: strings.TrimSpace(*toFolder),
			Name:         strings.TrimSpace(*name),
			Apply:        *applyNow,
		})
		if err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, res)
		}
		fmt.Fprintf(stdout, "已保存自动规则: %s (id=%s -> %s)\n", res.Rule.Name, res.Rule.ID, res.Rule.TargetFolderName)
		if *applyNow {
			fmt.Fprintf(stdout, "已顺带归类存量邮件: %d 封\n", res.AppliedCount)
		}
		return nil

	case "toggle":
		fs := newSubFlagSet("rules toggle")
		enable := fs.Bool("enable", false, "启用规则")
		disable := fs.Bool("disable", false, "停用规则")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *enable == *disable {
			return errors.New("请指定 --enable 或 --disable")
		}
		if fs.NArg() == 0 {
			return errors.New("用法: plume rules toggle --enable|--disable <rule-id>")
		}
		id := strings.TrimSpace(fs.Arg(0))
		if err := cli.ToggleRule(ctx, id, *enable); err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, map[string]any{"ok": true, "id": id, "enabled": *enable})
		}
		state := "已停用"
		if *enable {
			state = "已启用"
		}
		fmt.Fprintf(stdout, "规则 %s %s\n", id, state)
		return nil

	case "apply":
		if len(rest) == 0 {
			return errors.New("用法: plume rules apply <rule-id>")
		}
		res, err := cli.ApplyRule(ctx, strings.TrimSpace(rest[0]))
		if err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, res)
		}
		fmt.Fprintf(stdout, "规则 %s 应用完成，移动 %d 封邮件\n", res.RuleID, res.MovedCount)
		return nil

	case "delete", "rm":
		if len(rest) == 0 {
			return errors.New("用法: plume rules delete <rule-id>")
		}
		id := strings.TrimSpace(rest[0])
		if err := cli.DeleteRule(ctx, id); err != nil {
			return err
		}
		if jsonOut {
			return writeJSONOut(stdout, map[string]any{"ok": true, "id": id})
		}
		fmt.Fprintf(stdout, "已删除规则 %s\n", id)
		return nil

	default:
		return fmt.Errorf("未知 rules 子命令 %q（支持 list / add / toggle / apply / delete）", sub)
	}
}

func cmdRulesList(ctx context.Context, cli *control.Client, args []string, jsonOut bool, stdout io.Writer) error {
	fs := newSubFlagSet("rules list")
	account := fs.String("account", "", "按账号 ID 或邮箱筛选")
	if err := fs.Parse(args); err != nil {
		return err
	}
	list, err := cli.ListRules(ctx, strings.TrimSpace(*account))
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSONOut(stdout, list)
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tENABLED\tTYPE\tMATCH\tTARGET\tMATCHED")
	for _, r := range list {
		fmt.Fprintf(tw, "%s\t%v\t%s\t%s\t%s\t%d\n",
			r.ID, r.Enabled, r.MatchType, r.MatchValue, r.TargetFolderName, r.MatchedCount)
	}
	return tw.Flush()
}

func collectMessageIDs(posArgs []string, useStdin bool, stdin io.Reader) ([]string, error) {
	seen := map[string]struct{}{}
	var out []string
	add := func(raw string) {
		for _, part := range strings.Fields(raw) {
			id := strings.TrimSpace(part)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	for _, a := range posArgs {
		add(a)
	}
	if useStdin && stdin != nil {
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			add(sc.Text())
		}
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("读取标准输入失败: %w", err)
		}
	}
	return out, nil
}

func printAccountsTable(w io.Writer, items []control.AccountItem) error {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tEMAIL\tLABEL\tPROVIDER\tLAST_SYNC")
	for _, a := range items {
		ts := "-"
		if !a.LastSyncAt.IsZero() {
			ts = a.LastSyncAt.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a.ID, a.Email, a.Label, a.Provider, ts)
	}
	return tw.Flush()
}

func printMessagesTable(w io.Writer, res control.MessageListResponse) error {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFLAGS\tDATE\tFROM\tSUBJECT")
	for _, m := range res.Messages {
		flags := ""
		if m.Unread {
			flags += "U"
		} else {
			flags += "-"
		}
		if m.Starred {
			flags += "*"
		} else {
			flags += "-"
		}
		if m.HasAttach {
			flags += "@"
		} else {
			flags += "-"
		}
		from := m.FromEmail
		if m.FromName != "" {
			from = m.FromName + " <" + m.FromEmail + ">"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			m.ID, flags, m.Date.Local().Format("2006-01-02 15:04"),
			clipCell(from, 36), clipCell(m.Subject, 56))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "共匹配 %d 封（显示 %d~%d）\n", res.Total, res.Offset+min(1, len(res.Messages)), res.Offset+len(res.Messages))
	return nil
}

func printActionResult(w io.Writer, res control.ActionResult) error {
	if res.DryRun {
		fmt.Fprintf(w, "[预演] 动作 %s 将影响 %d 封邮件：\n", res.Action, res.Matched)
		for _, item := range res.Preview {
			fmt.Fprintf(w, "  - %s | %s | %s -> %s\n", item.ID, item.FromEmail, clipCell(item.Subject, 48), item.TargetInfo)
		}
		if len(res.NotFound) > 0 {
			fmt.Fprintf(w, "未找到 ID: %s\n", strings.Join(res.NotFound, ", "))
		}
		return nil
	}
	fmt.Fprintf(w, "动作 %s 完成：匹配 %d 封，成功 %d 封，失败 %d 封\n", res.Action, res.Matched, res.Succeeded, res.Failed)
	if len(res.NotFound) > 0 {
		fmt.Fprintf(w, "未找到 ID: %s\n", strings.Join(res.NotFound, ", "))
	}
	for _, e := range res.Errors {
		fmt.Fprintf(w, "错误: %s\n", e)
	}
	return nil
}

func clipCell(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes-1 {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

func modeDisplayLabel(mode string) string {
	switch store.NormalizeCLIAccessMode(mode) {
	case store.CLIAccessReadOnly:
		return "仅读取与同步 (readonly)"
	case store.CLIAccessOrganize:
		return "允许整理与建规则 (organize)"
	default:
		return "已关闭 (off)"
	}
}

func newSubFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

func writeJSONOut(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func printRootHelp(w io.Writer) {
	fmt.Fprint(w, `Plume 命令行工具（面向本地 AI 自动化整理邮件；需在 Plume 设置 → AI 助手 中主动开启）

用法:
  plume [--json] [--data-dir <目录>] [--run-file <路径>] <子命令> [参数]

只读与同步命令（readonly / organize 均可用）:
  status        查看运行状态、权限档位与缓存概况
  accounts      列出已接入邮箱账号（不含密码或令牌）
  folders       列出文件夹及全量缓存进度（含 hasMore）
  sync          同步邮件（加 --all 分页拉齐全部历史邮件，加 --all-folders 覆盖全部目录）
  list          列出邮件精简元数据（支持 --folder / --unread / --starred / --from / --since / --limit）
  search        检索邮件（默认本地 FTS5，加 --remote 查云端）
  show          按需读取单封邮件纯文本正文（支持 --max-chars / --fetch-remote）
  rules list    查看已配置的自动分类规则

整理与建规则命令（仅 organize 档位可用，不提供发信、草稿与永久删除）:
  folder        创建或重命名云端自定义文件夹（create / rename）
  move          批量移动邮件到指定文件夹（支持 --stdin 与 --dry-run）
  archive       批量归档或取消归档邮件（支持 --undo / --stdin / --dry-run）
  mark          批量设置已读/未读、红旗状态（--read / --unread / --star / --unstar）
  trash         批量移至废纸篓（保留原目录可还原，支持 --stdin / --dry-run）
  restore       从废纸篓还原邮件至原目录
  rules         管理自动分类规则（list / add / toggle / apply / delete）

其他:
  version       显示版本信息
  help [命令]   查看指定子命令详细用法
`)
}

func printCommandHelp(w io.Writer, cmd string) error {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "sync":
		fmt.Fprint(w, `用法: plume sync [选项] [--json]
  --account <id|email>  仅同步指定账号
  --folder <id|name>    仅同步指定文件夹
  --all                 分页拉取目标文件夹的全部历史邮件到本地缓存
  --all-folders         同步非废纸篓/垃圾箱的全部目录
  --limit <n>           增量同步时的单目录拉取上限（10~500）
`)
	case "list", "ls":
		fmt.Fprint(w, `用法: plume list [选项] [--json]
  --account <id|email>  按账号过滤
  --folder <id|name>    按文件夹 ID、名称或角色过滤（如 INBOX、财务账单）
  --unread / --read     按未读或已读过滤
  --starred             仅看红旗邮件
  --from <keyword>      按发件人过滤
  --since <YYYY-MM-DD>  起始日期
  --before <YYYY-MM-DD> 截止日期
  --offset <n>          分页偏移量
  --limit <n>           单页数量（默认 50，最大 500）
`)
	case "search":
		fmt.Fprint(w, `用法: plume search <关键词> [选项] [--json]
  --account <id|email>  按账号过滤
  --folder <id|name>    按文件夹过滤
  --field <type>        all | from | to | subject | body | attachment
  --remote              使用云端 IMAP 搜索（默认使用本地 FTS5）
  --limit <n>           最大返回数量（默认 50）
`)
	case "show", "read":
		fmt.Fprint(w, `用法: plume show <msg-id> [--max-chars 8000] [--fetch-remote] [--json]
`)
	case "folder":
		fmt.Fprint(w, `用法:
  plume folder create --account <id|email> <名称> [--json]
  plume folder rename --account <id|email> <旧文件夹> <新名称> [--json]
`)
	case "move", "mv":
		fmt.Fprint(w, `用法: plume move --to <目标文件夹> [--account <id|email>] [--stdin] [--dry-run] <msg-id>... [--json]
`)
	case "archive":
		fmt.Fprint(w, `用法: plume archive [--undo] [--stdin] [--dry-run] <msg-id>... [--json]
`)
	case "mark":
		fmt.Fprint(w, `用法: plume mark [--read|--unread] [--star|--unstar] [--stdin] <msg-id>... [--json]
`)
	case "trash":
		fmt.Fprint(w, `用法: plume trash [--stdin] [--dry-run] <msg-id>... [--json]
`)
	case "restore":
		fmt.Fprint(w, `用法: plume restore [--stdin] <msg-id>... [--json]
`)
	case "rules", "rule":
		fmt.Fprint(w, `用法:
  plume rules list [--account <id|email>] [--json]
  plume rules add --account <id|email> (--sender <addr> | --subject <kw>) --to <目标文件夹> [--name <名称>] [--apply] [--json]
  plume rules toggle --enable|--disable <rule-id> [--json]
  plume rules apply <rule-id> [--json]
  plume rules delete <rule-id> [--json]
`)
	default:
		printRootHelp(w)
	}
	return nil
}
