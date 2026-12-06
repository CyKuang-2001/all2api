package admin

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
)

// logsHandler GET /api/admin/logs?page=&size=&status=&model=&days=
// 对齐参考项目 logs 接口的查询语义（JSON state 版，内存过滤）。
func (h *Handler) logsHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}
	days, _ := strconv.Atoi(q.Get("days"))
	status := q.Get("status")
	model := q.Get("model")

	h.mu.Lock()
	all := make([]domain.RequestLog, len(h.state.RequestLogs))
	copy(all, h.state.RequestLogs)
	h.mu.Unlock()

	var filtered []domain.RequestLog
	for _, l := range all {
		if days > 0 && l.TS < time.Now().Unix()-int64(days)*86400 {
			continue
		}
		if status == "ok" && (l.Status < 200 || l.Status >= 300) {
			continue
		}
		if status == "error" && l.Status >= 200 && l.Status < 300 {
			continue
		}
		if model != "" && !containsFold(l.Model, model) && !containsFold(l.MappedModel, model) {
			continue
		}
		filtered = append(filtered, l)
	}
	total := len(filtered)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	writeOK(w, map[string]any{"total": total, "items": filtered[start:end]})
}

func containsFold(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		ls := toLower(s)
		lsub := toLower(sub)
		for i := 0; i+len(lsub) <= len(ls); i++ {
			if ls[i:i+len(lsub)] == lsub {
				return true
			}
		}
		return false
	})()
}

func toLower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 32
		}
	}
	return string(b)
}

// usageSummaryHandler GET /api/admin/usage/summary — 仪表盘统计
// （今日/7 天/累计：请求数、token、失败数；top 模型；14 天日趋势）。
func (h *Handler) usageSummaryHandler(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	logs := make([]domain.RequestLog, len(h.state.RequestLogs))
	copy(logs, h.state.RequestLogs)
	h.mu.Unlock()

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	weekStart := now.Unix() - 7*86400

	type agg struct{ req, fail, ptok, ctok int }
	bucket := func(from int64) agg {
		var a agg
		for _, l := range logs {
			if l.TS < from {
				continue
			}
			a.req++
			if l.Status < 200 || l.Status >= 300 {
				a.fail++
			}
			a.ptok += l.PromptTokens
			a.ctok += l.CompletionTokens
		}
		return a
	}
	td := bucket(todayStart)
	wk := bucket(weekStart)
	al := bucket(0)

	// 14 天日趋势（按天聚合请求 token）。
	type dayRow struct {
		Day    string `json:"day"`
		Req    int    `json:"requests"`
		Tokens int    `json:"tokens"`
		Failed int    `json:"failed"`
	}
	trendMap := map[string]*dayRow{}
	var days []string
	for i := 13; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		days = append(days, d)
		trendMap[d] = &dayRow{Day: d}
	}
	for _, l := range logs {
		d := time.Unix(l.TS, 0).Format("2006-01-02")
		if row, ok := trendMap[d]; ok {
			row.Req++
			row.Tokens += l.PromptTokens + l.CompletionTokens
			if l.Status < 200 || l.Status >= 300 {
				row.Failed++
			}
		}
	}
	trend := make([]*dayRow, 0, len(days))
	for _, d := range days {
		trend = append(trend, trendMap[d])
	}

	// top 模型
	modelScore := map[string]int{}
	for _, l := range logs {
		modelScore[l.Model] += 1 + l.PromptTokens + l.CompletionTokens
	}
	topModel := ""
	topScore := 0
	names := make([]string, 0, len(modelScore))
	for k := range modelScore {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return modelScore[names[i]] > modelScore[names[j]] })
	if len(names) > 0 {
		topModel, topScore = names[0], modelScore[names[0]]
	}

	// key 维度活跃数
	keySet := map[string]bool{}
	for _, l := range logs {
		if l.KeyID != "" {
			keySet[l.KeyID] = true
		}
	}

	writeOK(w, map[string]any{
		"today_requests":  td.req,
		"today_tokens":    td.ptok + td.ctok,
		"today_failed":    td.fail,
		"week_requests":   wk.req,
		"week_tokens":     wk.ptok + wk.ctok,
		"week_failed":     wk.fail,
		"total_requests":  al.req,
		"total_tokens":    al.ptok + al.ctok,
		"total_failed":    al.fail,
		"active_keys":     len(keySet),
		"top_model":       topModel,
		"top_model_score": topScore,
		"trend":           trend,
	})
}
