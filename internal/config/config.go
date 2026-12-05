package config

import (
	"encoding/json"
	"fmt"
	"os"
)

// Load 从 JSON 文件加载配置；文件不存在时返回默认配置。
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("读取配置文件失败: %w", err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, fmt.Errorf("解析配置文件失败: %w", err)
	}
	return cfg, nil
}

// Validate 校验配置最小约束。
func (c Config) Validate() error {
	if c.Listen == "" {
		return fmt.Errorf("listen 不能为空")
	}
	if c.DataFile == "" {
		return fmt.Errorf("data_file 不能为空")
	}
	if c.RequestTimeout.Duration <= 0 {
		return fmt.Errorf("request_timeout 必须大于 0")
	}
	return nil
}
