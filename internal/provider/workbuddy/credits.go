// Package workbuddy — credits.go 积分余额查询与模型清单动态获取。
// 协议事实来源：workbuddy-manager server/services/tencent.py（MIT）+ realm.py。
package workbuddy

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// billingBaseFor 返回该账号 billing 域基址：CN → www.codebuddy.cn；Global → www.workbuddy.ai。
func (p *Provider) billingBaseFor(c *Credential) string {
	if c.Realm == "global" {
		if p.cfg.ChatBaseGlobal != "" {
			return strings.TrimRight(strings.Replace(p.cfg.ChatBaseGlobal, "copilot", "www", 1), "/")
		}
		return "https://www.workbuddy.ai"
	}
	return "https://www.codebuddy.cn"
}

// billingPaths user-resource 候选路径（CN 只 /v2；Global 无前缀优先）。
func billingPaths(realm string) []string {
	if realm == "global" {
		return []string{"/billing/meter/get-user-resource", "/v2/billing/meter/get-user-resource"}
	}
	return []string{"/v2/billing/meter/get-user-resource"}
}

// billingUA billing 域单段 UA。
func billingUA() string { return "WorkBuddy/" + defaultClientVersion }

// CreditsResult 一次积分查询结果。
type CreditsResult struct {
	OK       bool
	Credits  float64
	Message  string
	Expiries []expiryItem
}

type expiryItem struct {
	At     int64   `json:"at"`
	Amount float64 `json:"amount"`
}

// FetchCreditsFor 对指定凭据查询实时积分。
func (p *Provider) FetchCreditsFor(c *Credential) CreditsResult {
	body := map[string]any{
		"PageNumber":               1,
		"PageSize":                 100,
		"ProductCode":              "p_tcaca",
		"Status":                   []int{0, 3},
		"PackageEndTimeRangeBegin": time.Now().Format("2006-01-02 15:04:05"),
		"PackageEndTimeRangeEnd":   time.Now().Add(365 * 101 * 24 * time.Hour).Format("2006-01-02 15:04:05"),
	}
	b, _ := json.Marshal(body)
	base := p.billingBaseFor(c)
	for _, path := range billingPaths(c.Realm) {
		req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(string(b)))
		if err != nil {
			return CreditsResult{OK: false, Message: err.Error()}
		}
		p.applyBillingHeaders(req, c)
		resp, err := p.httpClient.Do(req)
		if err != nil {
			return CreditsResult{OK: false, Message: err.Error()}
		}
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			continue // 尝试下一个候选路径
		}
		var env struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		dec := json.NewDecoder(resp.Body)
		decErr := dec.Decode(&env)
		resp.Body.Close()
		if decErr != nil {
			return CreditsResult{OK: false, Message: "响应解析失败"}
		}
		if env.Code != 0 {
			return CreditsResult{OK: false, Message: fmt.Sprintf("查询失败 code=%d", env.Code)}
		}
		total, expiries, perr := parseResourceAccounts(env.Data)
		if perr != "" {
			return CreditsResult{OK: false, Message: perr}
		}
		return CreditsResult{OK: true, Credits: total, Message: "查询成功", Expiries: expiries}
	}
	return CreditsResult{OK: false, Message: "所有候选路径均 404"}
}

// applyBillingHeaders 构造 billing 域请求头（身份头 + UA 单段）。
func (p *Provider) applyBillingHeaders(req *http.Request, c *Credential) {
	origin := originFor(c)
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json")
	if c.Realm == "global" {
		h.Set("Accept-Language", "en-US")
	} else {
		h.Set("Accept-Language", "zh-CN")
	}
	h.Set("X-Requested-With", "XMLHttpRequest")
	h.Set("X-CodeBuddy-Request", "1")
	h.Set("User-Agent", billingUA())
	h.Set("Origin", origin)
	h.Set("Referer", origin+"/")
	if c.AccessToken != "" {
		h.Set("Authorization", "Bearer "+c.AccessToken)
	}
	if c.UID != "" {
		h.Set("X-User-Id", c.UID)
		h.Set("X-Machine-ID", stableID(c.UID, "machine"))
		h.Set("X-Session-ID", stableID(c.UID, "session"))
	}
	if c.EnterpriseID != "" {
		h.Set("X-Enterprise-Id", c.EnterpriseID)
		h.Set("X-Tenant-Id", c.EnterpriseID)
	}
	if c.Domain != "" {
		h.Set("X-Domain", c.Domain)
	}
	if dt := c.DeviceToken; dt != "" {
		h.Set("X-Device-Token", dt)
	}
}

// parseResourceAccounts 解析套餐数组（逐层拆信封）并按上游口径求和。
func parseResourceAccounts(data json.RawMessage) (float64, []expiryItem, string) {
	if len(data) == 0 {
		return 0, nil, "响应结构无法识别"
	}
	cur := any(map[string]any{})
	if json.Unmarshal(data, &cur) != nil {
		return 0, nil, "响应结构无法识别"
	}
	var accounts []map[string]any
	for depth := 0; depth < 4; depth++ {
		switch v := cur.(type) {
		case map[string]any:
			if accs, ok := v["Accounts"].([]any); ok {
				for _, a := range accs {
					if m, ok := a.(map[string]any); ok {
						accounts = append(accounts, m)
					}
				}
				break
			}
			unwrapped := false
			for _, key := range []string{"Response", "Data", "data", "response"} {
				if next, ok := v[key]; ok {
					cur = next
					unwrapped = true
					break
				}
			}
			if !unwrapped {
				return 0, nil, "响应结构无法识别"
			}
		case []any:
			for _, a := range v {
				if m, ok := a.(map[string]any); ok {
					accounts = append(accounts, m)
				}
			}
			depth = 4 // 终止
		default:
			return 0, nil, "响应结构无法识别"
		}
	}
	// 与上游同序：逐套餐钳负值再累加。
	var total float64
	var expiries []expiryItem
	for _, item := range accounts {
		remain := packageRemain(item)
		total += remain
		if remain > 0 {
			if at := packageExpiry(item); at != nil {
				expiries = append(expiries, expiryItem{At: *at, Amount: roundCredits(remain)})
			}
		}
	}
	for i, j := 0, len(expiries)-1; i < j; i, j = i+1, j-1 { // 升序
		expiries[i], expiries[j] = expiries[j], expiries[i]
	}
	return roundCredits(total), expiries, ""
}

func num(item map[string]any, key string) float64 {
	v, ok := item[key].(float64)
	if !ok {
		return 0
	}
	return v
}

func packageRemain(item map[string]any) float64 {
	size := num(item, "CycleCapacitySize")
	if size > 0 {
		remain := math.Min(math.Max(num(item, "CycleCapacityRemain"), 0), size)
		used := size - remain
		if cu := num(item, "CycleCapacityUsed"); cu > used {
			used = cu
			if size >= used {
				remain = size - used
			}
		}
		return remain
	}
	return num(item, "CapacityRemain")
}

func packageExpiry(item map[string]any) *int64 {
	raw, ok := item["CycleEndTime"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	// 上游给 UTC+8 墙钟，显式 +08:00 解析。
	loc := time.FixedZone("CST", 8*3600)
	t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, loc)
	if err != nil {
		return nil
	}
	epoch := t.Unix()
	return &epoch
}

func roundCredits(v float64) float64 {
	if v == math.Trunc(v) {
		return math.Trunc(v)
	}
	return math.Round(v*100) / 100
}

// FetchModelsDynamic 拉取账号可用 CLI 模型清单（真实上游，替代写死列表）。
// 端点：GET {chat}/v2/models（账号维度清单）。
func (p *Provider) FetchModelsDynamic(c *Credential) ([]string, error) {
	url := p.chatBaseFor(c) + "/v2/models"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	p.applyBillingHeaders(req, c) // 复用 billing 头（带身份）
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("模型清单 HTTP %d", resp.StatusCode)
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Models []struct {
				ID       string `json:"id"`
				Disabled bool   `json:"disabled"`
			} `json:"models"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, err
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("模型清单 code=%d", env.Code)
	}
	var out []string
	for _, m := range env.Data.Models {
		if m.ID != "" && !m.Disabled {
			out = append(out, m.ID)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("模型清单为空")
	}
	return out, nil
}
