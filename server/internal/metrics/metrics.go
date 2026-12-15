// Package metrics 提供轻量进程内 Prometheus 文本指标（无外部依赖）。
package metrics

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type requestKey struct {
	Method string
	Route  string
	Status int
}

type requestStat struct {
	Count       uint64
	DurationSum float64
}

// Registry 进程内 HTTP 指标注册表（并发安全）。
type Registry struct {
	mu       sync.Mutex
	started  time.Time
	requests map[requestKey]*requestStat
}

// Default 全局注册表。
var Default = &Registry{started: time.Now(), requests: map[requestKey]*requestStat{}}

// Observe 记录一次 HTTP 请求（route 使用 gin FullPath，未匹配路由记为 unmatched）。
func (r *Registry) Observe(method, route string, status int, seconds float64) {
	if route == "" {
		route = "unmatched"
	}
	k := requestKey{Method: method, Route: route, Status: status}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.requests[k]
	if st == nil {
		st = &requestStat{}
		r.requests[k] = st
	}
	st.Count++
	st.DurationSum += seconds
}

// Render 输出 Prometheus 文本格式的 HTTP 指标与运行时长。
func (r *Registry) Render() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := make([]requestKey, 0, len(r.requests))
	for k := range r.requests {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Route != keys[j].Route {
			return keys[i].Route < keys[j].Route
		}
		if keys[i].Method != keys[j].Method {
			return keys[i].Method < keys[j].Method
		}
		return keys[i].Status < keys[j].Status
	})
	var b strings.Builder
	b.WriteString("# HELP persona_http_requests_total HTTP 请求计数\n# TYPE persona_http_requests_total counter\n")
	for _, k := range keys {
		st := r.requests[k]
		fmt.Fprintf(&b, "persona_http_requests_total{method=%q,route=%q,status=%q} %d\n", k.Method, k.Route, fmt.Sprintf("%d", k.Status), st.Count)
	}
	b.WriteString("# HELP persona_http_request_duration_seconds_sum HTTP 请求耗时累计（秒）\n# TYPE persona_http_request_duration_seconds_sum counter\n")
	for _, k := range keys {
		st := r.requests[k]
		fmt.Fprintf(&b, "persona_http_request_duration_seconds_sum{method=%q,route=%q,status=%q} %g\n", k.Method, k.Route, fmt.Sprintf("%d", k.Status), st.DurationSum)
	}
	fmt.Fprintf(&b, "# HELP persona_uptime_seconds 进程运行时长（秒）\n# TYPE persona_uptime_seconds gauge\npersona_uptime_seconds %d\n", int64(time.Since(r.started).Seconds()))
	return b.String()
}
