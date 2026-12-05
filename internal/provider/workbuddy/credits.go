// Package workbuddy — credits.go 积分余额查询与模型清单动态获取。
// 协议事实来源：workbuddy-manager server/services/tencent.py（MIT）+ realm.py。
package workbuddy

import (
	"encoding/json"
	"fmt"
	"log"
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
		// 诊断：列出套餐明细（临时）
		if accounts := extractAccountsRaw(env.Data); accounts != nil {
			logPricingDebug(c.UID, accounts)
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

// parseResourceAccounts 解析套餐数组（逐层拆信封，严格对齐参考 _extract_resource_accounts）。
// 修复：遍历只走单一路径下钻，杜绝多层级重复累计；结果按套餐键去重。
func parseResourceAccounts(data json.RawMessage) (float64, []expiryItem, string) {
	if len(data) == 0 {
		return 0, nil, "响应结构无法识别"
	}
	var root any
	if json.Unmarshal(data, &root) != nil {
		return 0, nil, "响应结构无法识别"
	}
	cur := root
	var accounts []map[string]any
	found := false
	for depth := 0; depth < 4; depth++ {
		switch v := cur.(type) {
		case map[string]any:
			if accs, ok := v["Accounts"].([]any); ok {
				for _, a := range accs {
					if m, ok := a.(map[string]any); ok {
						accounts = append(accounts, m)
					}
				}
				found = true
			} else {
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
			}
		case []any:
			for _, a := range v {
				if m, ok := a.(map[string]any); ok {
					accounts = append(accounts, m)
				}
			}
			found = true
		default:
			return 0, nil, "响应结构无法识别"
		}
		if found {
			break
		}
	}
	if !found {
		return 0, nil, "响应结构无法识别"
	}
	// 与上游同序：逐套餐钳负值再累加；同套餐（同 CycleEndTime+同额度）去重，
	// 防止上游/信封重复列套餐导致余额翻倍。
	var total float64
	var expiries []expiryItem
	seen := map[string]bool{}
	for _, item := range accounts {
		remain := packageRemain(item)
		key := fmt.Sprintf("%v|%v|%v", item["CycleEndTime"], item["CapacityRemain"], item["CapacitySize"])
		if seen[key] {
			continue
		}
		seen[key] = true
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

// extractAccountsRaw 按参考信封逻辑取原始套餐数组（诊断用）。
func extractAccountsRaw(data json.RawMessage) []map[string]any {
	var root any
	if json.Unmarshal(data, &root) != nil {
		return nil
	}
	cur := root
	for depth := 0; depth < 4; depth++ {
		switch v := cur.(type) {
		case map[string]any:
			if accs, ok := v["Accounts"].([]any); ok {
				var out []map[string]any
				for _, a := range accs {
					if m, ok := a.(map[string]any); ok {
						out = append(out, m)
					}
				}
				return out
			}
			next := false
			for _, key := range []string{"Response", "Data", "data", "response"} {
				if v2, ok := v[key]; ok {
					cur = v2
					next = true
					break
				}
			}
			if !next {
				return nil
			}
		case []any:
			var out []map[string]any
			for _, a := range v {
				if m, ok := a.(map[string]any); ok {
					out = append(out, m)
				}
			}
			return out
		default:
			return nil
		}
	}
	return nil
}

// logPricingDebug 打积分明细日志（定位余额偏差用，临时诊断）。
func logPricingDebug(uid string, accounts []map[string]any) {
	for i, item := range accounts {
		log.Printf("DEBUG credits uid=%s 套餐[%d]: End=%v CapacityRemain=%v CycleRemain=%v CycleSize=%v",
			MaskUID(uid), i, item["CycleEndTime"], item["CapacityRemain"],
			item["CycleCapacityRemain"], item["CycleCapacitySize"])
	}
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

// getJSONAsAccount 以账号身份 GET（chat 域三段式 UA + 设备指纹头，对齐参考 _hdr）。
func (p *Provider) getJSONAsAccount(url string, c *Credential) []byte {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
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
	h.Set("User-Agent", p.userAgentFor(c))
	h.Set("Origin", origin)
	h.Set("Referer", origin+"/")
	if c.AccessToken != "" {
		h.Set("Authorization", "Bearer "+c.AccessToken)
	}
	if c.UID != "" {
		h.Set("X-Machine-ID", stableID(c.UID, "machine"))
		h.Set("X-Session-ID", stableID(c.UID, "session"))
	}
	resp, err := p.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return nil
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 8192)
	tmp := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if rerr != nil {
			break
		}
		if len(buf) > 4<<20 {
			break
		}
	}
	return buf
}

// FetchModelsDynamic 拉取账号可用模型清单（真实上游，替代写死列表）。
// 协议对齐参考 fetch_models：两路取数合并——
//  1. 企业端点：CN → GET {chat}/console/enterprises/personal/models（按 agents.cli 白名单过滤）
//  2. /v3/config：GET {chat}/v3/config（全量，v3 条目为主、企业端点补缺）
func (p *Provider) FetchModelsDynamic(c *Credential) ([]string, error) {
	base := p.chatBaseFor(c)
	entData := p.getJSONAsAccount(base+"/console/enterprises/personal/models", c)
	v3Data := p.getJSONAsAccount(base+"/v3/config", c)
	// 诊断：记录两路原始响应头 300 字节，定位凭据/头组问题。
	for label, data := range map[string][]byte{"ent": entData, "v3": v3Data} {
		if data == nil {
			log.Printf("DEBUG models %s: nil（HTTP 非 200 或网络失败）", label)
		} else {
			preview := string(data)
			if len(preview) > 300 {
				preview = preview[:300]
			}
			log.Printf("DEBUG models %s: %s", label, preview)
		}
	}
	if entData == nil && v3Data == nil {
		return nil, fmt.Errorf("企业端点与 /v3/config 均不可达")
	}
	// 各自解析为 id → 条目 与顺序；v3 在前、企业端点补缺（对齐参考合并口径）。
	v3IDs, v3Items := parseModelPayload(v3Data, c.Realm)
	entIDs, entItems := parseModelPayload(entData, c.Realm)
	if len(v3IDs) == 0 && len(entIDs) == 0 {
		return nil, fmt.Errorf("模型接口未返回任何可用模型")
	}
	merged := map[string]bool{}
	var order []string
	for _, src := range []([]string){v3IDs, entIDs} {
		for _, id := range src {
			if merged[id] {
				continue
			}
			merged[id] = true
			order = append(order, id)
		}
	}
	_ = v3Items
	_ = entItems
	if len(order) == 0 {
		return nil, fmt.Errorf("模型接口未返回任何可用模型")
	}
	return order, nil
}

// parseModelPayload 宽容解析两路响应为「id 列表」。
// CN 企业端点按 agents 里 name=cli 的 models 白名单过滤；v3/窄表全量。
// disabled 条目与非对话模型（nes-/completion-/codewise- 前缀、tiny 输出、文生图）剔除。
func parseModelPayload(raw []byte, realm string) (ids []string, items map[string]modelItem) {
	items = map[string]modelItem{}
	if len(raw) == 0 {
		return nil, items
	}
	// 拆信封：{"code":0,"data":...} → data；已拆过/裸形态直接用。
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) == nil && envelope.Data != nil && len(envelope.Data) > 0 {
		// 只有当 data 字段存在且 raw 顶层含 code/msg 时才拆（窄表数组形态没有）
		var probeCode map[string]any
		if json.Unmarshal(raw, &probeCode) == nil {
			if _, hasCode := probeCode["code"]; hasCode {
				raw = envelope.Data
			}
		}
	}
	var probe any
	if json.Unmarshal(raw, &probe) != nil {
		return nil, items
	}
	// 窄表：data 直接是模型名字符串数组
	if arr, ok := probe.([]any); ok {
		for _, v := range arr {
			if s, ok := v.(string); ok && s != "" {
				items[s] = modelItem{ID: s}
			}
		}
		return allEnabledIDs(items), items
	}
	obj, ok := probe.(map[string]any)
	if !ok {
		return nil, items
	}
	var cliIDs []string
	if agents, ok := obj["agents"].([]any); ok && realm != "global" {
		for _, ag := range agents {
			if m, ok := ag.(map[string]any); ok && m["name"] == "cli" {
				if ids, ok := m["models"].([]any); ok {
					for _, x := range ids {
						if s, ok := x.(string); ok && s != "" {
							cliIDs = append(cliIDs, s)
						}
					}
				}
				break
			}
		}
	}
	if models, ok := obj["models"].([]any); ok {
		for _, mv := range models {
			m, ok := mv.(map[string]any)
			if !ok {
				continue
			}
			id, _ := m["id"].(string)
			if id == "" {
				continue
			}
			reasoning, _ := m["reasoning"].(map[string]any)
			efforts := []string{}
			if effs, ok := reasoning["supportedEfforts"].([]any); ok {
				for _, e := range effs {
					if s, ok := e.(string); ok && s != "" {
						efforts = append(efforts, s)
					}
				}
			}
			de, _ := reasoning["defaultEffort"].(string)
			items[id] = modelItem{
				ID: id, Disabled: m["disabled"] == true,
				MaxOutputTokens: asInt(m["maxOutputTokens"]),
				DefaultEffort:   de, Efforts: efforts,
			}
		}
	}
	ids = cliIDs // CN 用白名单；空则回落全量未禁用
	if len(ids) == 0 {
		return allEnabledIDs(items), items
	}
	var out []string
	for _, id := range ids {
		// 白名单 id 可能不在 data.models（该字段可为 null）：直接收录。
		if item, ok := items[id]; ok && (item.Disabled || isNonChatModel(id, item.MaxOutputTokens)) {
			continue
		}
		out = append(out, id)
	}
	return out, items
}

func allEnabledIDs(items map[string]modelItem) []string {
	var out []string
	for id, item := range items {
		if !item.Disabled && !isNonChatModel(id, item.MaxOutputTokens) {
			out = append(out, id)
		}
	}
	return out
}

type modelItem struct {
	ID              string
	Disabled        bool
	MaxOutputTokens int
	DefaultEffort   string
	Efforts         []string
}

func asInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		var n int
		if _, err := fmt.Sscanf(t, "%d", &n); err == nil {
			return n
		}
	}
	return 0
}

// isNonChatModel 非对话模型剔除（对齐参考 _non_chat_model）。
func isNonChatModel(id string, maxOutputTokens int) bool {
	low := strings.ToLower(id)
	for _, prefix := range []string{"nes-", "completion-", "codewise-"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	if maxOutputTokens > 0 && maxOutputTokens <= 256 {
		return true
	}
	return false
}
