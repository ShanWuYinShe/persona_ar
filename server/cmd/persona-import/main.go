package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ShanWuYinShe/persona_ar/server/internal/fileimport"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pgmigrate"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("persona-import", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	dataRoot := flags.String("data-root", "", "文件数据根目录（通常为 deploy/data）")
	apply := flags.Bool("apply", false, "实际写入 DATABASE_URL；未设置时只做 dry-run 校验")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "不支持位置参数；请使用 -data-root 指定目录")
		return 2
	}
	if strings.TrimSpace(*dataRoot) == "" {
		fmt.Fprintln(os.Stderr, "必须通过 -data-root 指定文件数据根目录")
		return 2
	}

	snapshot, err := fileimport.Load(*dataRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "文件数据校验失败: %v\n", err)
		return 1
	}
	printReport("文件快照校验通过", snapshot.LoadReport)
	if !*apply {
		fmt.Println("dry-run 完成，未连接或修改数据库；确认后追加 -apply 执行导入")
		return 0
	}

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "-apply 需要 DATABASE_URL 环境变量")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "DATABASE_URL 格式无效")
		return 1
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接 Postgres 失败: %v\n", err)
		return 1
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "连接 Postgres 失败: %v\n", err)
		return 1
	}
	if err := pgmigrate.Migrate(ctx, pool); err != nil {
		fmt.Fprintf(os.Stderr, "Postgres 迁移失败: %v\n", err)
		return 1
	}
	report, err := fileimport.Import(ctx, pool, snapshot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "导入失败，事务已回滚: %v\n", err)
		return 1
	}
	printReport("Postgres 导入成功", report)
	return 0
}

func printReport(title string, report fileimport.Report) {
	fmt.Printf("%s\n", title)
	fmt.Printf("  账号=%d 总余额=%d分 兑换码=%d\n", report.Accounts, report.TotalBalanceFen, report.RedeemCodes)
	fmt.Printf("  订单=%d 退款=%d 流水=%d 流水累计=%d分\n", report.Orders, report.Refunds, report.LedgerEntries, report.LedgerDeltaFen)
	fmt.Printf("  审计=%d 公告=%d 记忆=%d 对话状态=%d 活跃角色=%d\n",
		report.AdminAuditEntries, report.Announcements, report.Memories, report.UserStates, report.ActivePersonas)
	fmt.Printf("  规范化：合并重复记忆=%d，修复重复/缺失邀请码=%d，修复 token_version=%d\n",
		report.MergedMemoryDuplicates, report.RepairedInviteCodes, report.RepairedTokenVersions)
}
