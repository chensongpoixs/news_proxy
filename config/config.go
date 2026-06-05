package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config 总配置结构
type Config struct {
	Server    ServerConfig    `yaml:"server"`
	LlamaCPP  LlamaCPPConfig  `yaml:"llamacpp"`
	Storage   StorageConfig   `yaml:"storage"`
}

// ServerConfig HTTP 服务配置
type ServerConfig struct {
	Listen string `yaml:"listen"`
}

// LlamaCPPConfig llama.cpp 连接配置
type LlamaCPPConfig struct {
	BaseURL       string  `yaml:"base_url"`
	ChatEndpoint  string  `yaml:"chat_endpoint"`
	Model         string  `yaml:"model"`
	Temperature   float64 `yaml:"temperature"`
	MaxTokens     int     `yaml:"max_tokens"`
	Timeout       int     `yaml:"timeout"`
}

// StorageConfig 存储配置
type StorageConfig struct {
	DataDir    string `yaml:"data_dir"`
	FilePrefix string `yaml:"file_prefix"`
}

// DefaultConfig 返回带默认值的配置
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Listen: ":9090",
		},
		LlamaCPP: LlamaCPPConfig{
			BaseURL:      "http://127.0.0.1:20002",
			ChatEndpoint: "/v1/chat/completions",
			Model:        "qwen2.5-7b-instruct",
			Temperature:  0.7,
			MaxTokens:    2048,
			Timeout:      120,
		},
		Storage: StorageConfig{
			DataDir:    "./data",
			FilePrefix: "",
		},
	}
}

// Load 从 YAML 文件加载配置，与默认值合并。
// 若文件不存在，返回默认配置且 error 为 nil（仅调用方可按需 warn）。
// 若文件存在但解析失败，返回 nil 和对应 error。
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config file: %w", err)
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config file: %w", err)
	}

	return cfg, nil
}
