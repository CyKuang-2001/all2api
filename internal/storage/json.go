// Package storage 定义状态持久化边界。
// M0 只提供 JSON 文件实现；业务层只依赖 Store 接口，未来可替换为 SQLite。
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/CyKuang-2001/all2api/internal/domain"
)

// Store 是业务层使用的状态存储抽象。
type Store interface {
	Load() (*domain.State, error)
	Save(*domain.State) error
	Path() string
}

// JSONStore 使用本地 JSON 文件保存状态。
// 写操作使用“临时文件 + rename”降低半写入风险，不支持多进程并发写。
type JSONStore struct {
	mu   sync.Mutex
	path string
}

// NewJSONStore 创建 JSON 存储。
func NewJSONStore(path string) *JSONStore {
	return &JSONStore{path: path}
}

// Path 返回状态文件路径。
func (s *JSONStore) Path() string { return s.path }

// Load 读取状态；文件不存在时返回默认状态。
func (s *JSONStore) Load() (*domain.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.NewState(), nil
		}
		return nil, fmt.Errorf("读取状态文件失败: %w", err)
	}
	var st domain.State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("解析状态文件失败: %w", err)
	}
	return &st, nil
}

// Save 原子保存状态。
func (s *JSONStore) Save(st *domain.State) error {
	if st == nil {
		return fmt.Errorf("状态不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if dir := filepath.Dir(s.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建状态目录失败: %w", err)
		}
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化状态失败: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("写入临时状态文件失败: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("提交状态文件失败: %w", err)
	}
	return nil
}
