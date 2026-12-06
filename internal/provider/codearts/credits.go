package codearts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	codeArtsCreditsPath    = "/snap-manager/v1/statistics/plugin"
	codeArtsCreditsTimeout = 15 * time.Second
)

type codeArtsCreditMetric struct {
	Name   string   `json:"name"`
	Amount float64  `json:"package_credit_amount"`
	Used   float64  `json:"package_credit_used"`
	Remain *float64 `json:"package_credit_remain"`
}

// FetchCredits 查询 CodeArts 当前积分余额。该统计端点为只读查询，不消耗积分。
func (p *Provider) FetchCredits(id string) (float64, bool, string) {
	target := p.credentialForID(id)
	if target == nil {
		return 0, false, "账号不存在"
	}

	ctx, cancel := context.WithTimeout(context.Background(), codeArtsCreditsTimeout)
	defer cancel()
	fresh, err := p.ensureFresh(ctx, target)
	if err != nil {
		log.Printf("WARN CodeArts 积分查询前续期失败 account=%s", id)
		return 0, false, "CodeArts 凭据续期失败"
	}

	resp, err := p.fetchCreditResponse(ctx, fresh)
	if err != nil {
		log.Printf("WARN CodeArts 积分查询失败 account=%s error=%v", id, err)
		return 0, false, "CodeArts 积分查询失败"
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		p.httpClient.CloseIdleConnections()
		resp, err = p.fetchCreditResponse(ctx, fresh)
		if err != nil {
			log.Printf("WARN CodeArts 积分重试失败 account=%s error=%v", id, err)
			return 0, false, "CodeArts 积分查询失败"
		}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		log.Printf("WARN CodeArts 积分响应读取失败 account=%s error=%v", id, err)
		return 0, false, "CodeArts 积分响应读取失败"
	}
	if resp.StatusCode != http.StatusOK {
		log.Printf("WARN CodeArts 积分查询上游错误 account=%s status=%d", id, resp.StatusCode)
		return 0, false, fmt.Sprintf("CodeArts 积分查询失败（HTTP %d）", resp.StatusCode)
	}

	credits, ok, err := parseCodeArtsCredits(raw)
	if err != nil {
		log.Printf("WARN CodeArts 积分响应解析失败 account=%s", id)
		return 0, false, "CodeArts 积分响应解析失败"
	}
	if !ok {
		return 0, false, "上游未返回积分套餐"
	}
	return credits, true, ""
}

func (p *Provider) fetchCreditResponse(ctx context.Context, session *Session) (*http.Response, error) {
	endpoint := strings.TrimRight(p.cfg.Endpoint, "/") + codeArtsCreditsPath
	identity := p.buildIdentityHeaders(session, "", newMessageID())
	delete(identity, "Agent-Type")
	identity["Content-Type"] = "application/json"
	identity["is_confidential"] = "false"
	for key, value := range identity {
		if value == "" {
			delete(identity, key)
		}
	}
	signed, err := signRequest(session.AccessKey, session.SecretKey, session.SecurityToken, http.MethodGet, endpoint, nil, identity)
	if err != nil {
		return nil, fmt.Errorf("签名失败: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("创建积分查询请求失败: %w", err)
	}
	if err := applyHeaders(req, signed); err != nil {
		return nil, fmt.Errorf("积分查询请求头无效: %w", err)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发送积分查询请求失败: %w", err)
	}
	return resp, nil
}

func parseCodeArtsCredits(raw []byte) (float64, bool, error) {
	var payload struct {
		Metrics []codeArtsCreditMetric `json:"metrics"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, false, fmt.Errorf("解析 CodeArts 积分统计失败: %w", err)
	}
	for _, metric := range payload.Metrics {
		if metric.Name != "usageTotalPackageCredit" {
			continue
		}
		remaining := metric.Amount - metric.Used
		if metric.Remain != nil {
			remaining = *metric.Remain
		}
		if remaining < 0 {
			remaining = 0
		}
		return remaining, true, nil
	}
	return 0, false, nil
}
