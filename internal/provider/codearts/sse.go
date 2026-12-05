package codearts

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// upstreamEvent 是 CodeArts 上游 SSE 数据帧（OpenAI 兼容）。
type upstreamEvent struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Created int64  `json:"created"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"delta"`
		Message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// streamFrames 解析上游 SSE 流并逐帧回调。
func streamFrames(r io.Reader, emit func(*protocol.StreamChunk) error) (frames int, err error) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, readErr := br.ReadString('\n')
		if readErr != nil && readErr != io.EOF {
			return frames, fmt.Errorf("读取上游流失败: %w", readErr)
		}
		line = strings.TrimRight(line, "\r\n")
		// 兼容 "data: {...}" 与 "data:{...}" 两种形态（真实上游为无空格形态）。
		var payload string
		if strings.HasPrefix(line, "data: ") {
			payload = strings.TrimPrefix(line, "data: ")
		} else if strings.HasPrefix(line, "data:") {
			payload = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		} else {
			if readErr == io.EOF {
				break
			}
			continue
		}
		{
			if payload == "[DONE]" {
				break
			}
			var ev upstreamEvent
			if json.Unmarshal([]byte(payload), &ev) == nil {
				frames++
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
							return frames, err
						}
					}
				}
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	return frames, nil
}

// aggregate 聚合上游 SSE 为非流式响应（公开模型名对外）。
func aggregate(r io.Reader, publicModel string) (*protocol.ChatResponse, error) {
	var content strings.Builder
	var id string
	var created int64
	finish := "stop"
	frames, err := streamFrames(r, func(chunk *protocol.StreamChunk) error {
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
				finish = *choice.FinishReason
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
	out, _ := json.Marshal(content.String())
	return &protocol.ChatResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: created,
		Model:   publicModel,
		Choices: []protocol.ChatChoice{{
			Index:        0,
			Message:      protocol.ChatMessage{Role: "assistant", Content: out},
			FinishReason: finish,
		}},
	}, nil
}

// parseContent 把 content RawMessage 归一为字符串。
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
