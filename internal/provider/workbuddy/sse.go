package workbuddy

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// upstreamEvent 是上游 SSE 数据帧的最小结构。
type upstreamEvent struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Created int64  `json:"created"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Role             string          `json:"role"`
			Content          json.RawMessage `json:"content"`
			ReasoningContent string          `json:"reasoning_content"`
		} `json:"delta"`
		Message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *protocol.Usage `json:"usage"`
}

// parseContent 把 content 归一为字符串。
func parseContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return ""
}

// streamFrames 解析上游 SSE 流，逐帧回调。
// 只处理 "data: " 行；[DONE] 结束；无效 JSON 帧忽略。
func streamFrames(r io.Reader, emit func(*protocol.StreamChunk) error) (usedID, usedModel string, usedCreated int64, frames int, err error) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, readErr := br.ReadString('\n')
		if readErr != nil && readErr != io.EOF {
			return usedID, usedModel, usedCreated, frames, fmt.Errorf("读取上游流失败: %w", readErr)
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "data: ") {
			payload := strings.TrimPrefix(line, "data: ")
			if payload == "[DONE]" {
				break
			}
			var ev upstreamEvent
			if err := json.Unmarshal([]byte(payload), &ev); err != nil {
				// 无效帧按协议事实静默忽略。
				if readErr == io.EOF {
					break
				}
				continue
			}
			frames++
			if usedID == "" && ev.ID != "" {
				usedID = ev.ID
			}
			if usedModel == "" && ev.Model != "" {
				usedModel = ev.Model
			}
			if usedCreated == 0 && ev.Created != 0 {
				usedCreated = ev.Created
			}
			for _, ch := range ev.Choices {
				text := parseContent(ch.Delta.Content)
				if text == "" {
					text = parseContent(ch.Message.Content)
				}
				role := ch.Delta.Role
				if role == "" {
					role = ch.Message.Role
				}
				chunk := &protocol.StreamChunk{
					ID:      ev.ID,
					Object:  "chat.completion.chunk",
					Created: ev.Created,
					Model:   ev.Model,
					Choices: []protocol.StreamChoice{{
						Index: ch.Index,
						Delta: protocol.ChatMessage{Role: role},
					}},
				}
				if text != "" {
					content, _ := json.Marshal(text)
					chunk.Choices[0].Delta.Content = content
				}
				if ch.FinishReason != "" {
					fr := ch.FinishReason
					chunk.Choices[0].FinishReason = &fr
				}
				if emit != nil {
					if err := emit(chunk); err != nil {
						return usedID, usedModel, usedCreated, frames, err
					}
				}
			}
			// Upstream include_usage frame: choices empty but usage present; forward for aggregation.
			if ev.Usage != nil {
				uchunk := &protocol.StreamChunk{
					ID:      ev.ID,
					Object:  "chat.completion.chunk",
					Created: ev.Created,
					Model:   ev.Model,
					Usage:   ev.Usage,
				}
				if emit != nil {
					if err := emit(uchunk); err != nil {
						return usedID, usedModel, usedCreated, frames, err
					}
				}
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	return usedID, usedModel, usedCreated, frames, nil
}

// aggregate 把上游 SSE 聚合成非流式响应。
func aggregate(r io.Reader, model string) (*protocol.ChatResponse, error) {
	var content strings.Builder
	var reasoning strings.Builder
	var id string
	var created int64
	var finishReason = "stop"
	_, _, c, frames, err := streamFrames(r, func(chunk *protocol.StreamChunk) error {
		if id == "" {
			id = chunk.ID
		}
		if created == 0 {
			created = chunk.Created
		}
		for _, choice := range chunk.Choices {
			if txt := parseContent(choice.Delta.Content); txt != "" {
				content.WriteString(txt)
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				finishReason = *choice.FinishReason
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if frames == 0 {
		return nil, fmt.Errorf("上游返回空流")
	}
	if created == 0 {
		created = c
	}
	_ = reasoning
	respContent, _ := json.Marshal(content.String())
	return &protocol.ChatResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: created,
		Model:   model,
		Choices: []protocol.ChatChoice{{
			Index:        0,
			Message:      protocol.ChatMessage{Role: "assistant", Content: respContent},
			FinishReason: finishReason,
		}},
	}, nil
}
