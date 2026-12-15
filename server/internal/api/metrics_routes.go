package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/metrics"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

// metricsMiddleware 记录 HTTP 请求计数与耗时（路由模板而非原始路径，避免高基数）。
func metricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		metrics.Default.Observe(c.Request.Method, c.FullPath(), c.Writer.Status(), time.Since(start).Seconds())
	}
}

// handleMetrics 暴露 Prometheus 文本指标：HTTP 请求、账号/余额/收入/会员/订单与运行时长。
func handleMetrics(c *gin.Context, svc *pay.Service) {
	var b strings.Builder
	b.WriteString(metrics.Default.Render())
	users, totalBalance, revenue := billing.DefaultStore.SummaryStats()
	fmt.Fprintf(&b, "# HELP persona_users 注册用户数\n# TYPE persona_users gauge\npersona_users %d\n", users)
	fmt.Fprintf(&b, "# HELP persona_balance_fen_total 用户余额合计（分）\n# TYPE persona_balance_fen_total gauge\npersona_balance_fen_total %d\n", totalBalance)
	fmt.Fprintf(&b, "# HELP persona_revenue_fen_total 支付充值合计（分）\n# TYPE persona_revenue_fen_total counter\npersona_revenue_fen_total %d\n", revenue)
	fmt.Fprintf(&b, "# HELP persona_active_members 有效会员数\n# TYPE persona_active_members gauge\npersona_active_members %d\n", billing.DefaultStore.ActiveMembers())
	paid := 0
	if svc != nil {
		paid = svc.PaidOrdersCount()
	}
	fmt.Fprintf(&b, "# HELP persona_paid_orders 已支付订单数\n# TYPE persona_paid_orders gauge\npersona_paid_orders %d\n", paid)
	fmt.Fprintf(&b, "# HELP persona_build_info 构建信息\n# TYPE persona_build_info gauge\npersona_build_info{version=%q} 1\n", ServerVersion)
	c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(b.String()))
}
