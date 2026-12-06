// Package app 负责依赖装配与服务生命周期。
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/config"
	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/httpapi/admin"
	"github.com/CyKuang-2001/all2api/internal/httpapi/inference"
	"github.com/CyKuang-2001/all2api/internal/provider"
	"github.com/CyKuang-2001/all2api/internal/provider/codearts"
	"github.com/CyKuang-2001/all2api/internal/provider/workbuddy"
	"github.com/CyKuang-2001/all2api/internal/storage"
	"github.com/CyKuang-2001/all2api/internal/webui"
)

// Application 是一次运行所需的依赖集合。
type Application struct {
	Config   config.Config
	Store    storage.Store
	State    *domain.State
	Registry *provider.Registry
}

// Build 创建应用依赖，不启动后台任务。
func Build(cfg config.Config) (*Application, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	store := storage.NewJSONStore(cfg.DataFile)
	st, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("加载状态失败: %w", err)
	}
	if st.SchemaVersion == 0 {
		if err := store.Save(st); err != nil {
			return nil, fmt.Errorf("初始化状态失败: %w", err)
		}
	}
	reg := provider.NewRegistry()
	if err := reg.Register(provider.Echo{}); err != nil {
		return nil, fmt.Errorf("注册 echo provider 失败: %w", err)
	}
	// WorkBuddy Provider 按配置启用；未配置或凭据为空时不影响 echo 启动。
	if cfg.WorkBuddy.Enable {
		wbCfg := workbuddy.Config{
			Enable: cfg.WorkBuddy.Enable, AuthDir: cfg.WorkBuddy.AuthDir,
			ChatBaseCN: cfg.WorkBuddy.ChatBaseCN, ChatBaseGlobal: cfg.WorkBuddy.ChatBaseGlobal,
			ClientVersion: cfg.WorkBuddy.ClientVersion, CliVersion: cfg.WorkBuddy.CliVersion,
			UserAgent: cfg.WorkBuddy.UserAgent, DeviceToken: cfg.WorkBuddy.DeviceToken,
			Timeout: cfg.WorkBuddy.Timeout.Duration,
		}
		wb, err := workbuddy.New(wbCfg)
		if err != nil {
			return nil, fmt.Errorf("初始化 WorkBuddy provider 失败: %w", err)
		}
		if err := reg.Register(wb); err != nil {
			return nil, fmt.Errorf("注册 WorkBuddy provider 失败: %w", err)
		}
		// WorkBuddy 模型不预写 state：启动不发起上游探测；
		// 模型清单由面板「一键刷新」实时拉取后注入。
	}
	// CodeArts Provider 按配置启用；无凭据时也能启动（运行时模型探测失败会走配置兜底）。
	if cfg.CodeArts.Enable {
		callbackPort := 0
		if _, rawPort, err := net.SplitHostPort(cfg.Listen); err == nil {
			if port, err := strconv.Atoi(rawPort); err == nil && port >= 10000 {
				callbackPort = port
			}
		}
		caCfg := codearts.Config{
			Enable: cfg.CodeArts.Enable, AuthDir: cfg.CodeArts.AuthDir,
			CallbackPort: callbackPort,
			UserDataDir:  cfg.CodeArts.UserDataDir,
			Endpoint:     cfg.CodeArts.Endpoint, TokenEndpoint: cfg.CodeArts.TokenEndpoint,
			Timeout: cfg.CodeArts.Timeout.Duration, Models: cfg.CodeArts.Models,
			IdentityHeaders: cfg.CodeArts.IdentityHeaders,
		}
		ca, err := codearts.New(caCfg)
		if err != nil {
			return nil, fmt.Errorf("初始化 CodeArts provider 失败: %w", err)
		}
		if err := reg.Register(ca); err != nil {
			return nil, fmt.Errorf("注册 CodeArts provider 失败: %w", err)
		}
		// 启动时只写配置兜底模型；不做网络探测，避免启动被上游拖慢或阻断。
		for _, m := range caCfg.Models {
			if !hasModel(st, m) {
				st.Models = append(st.Models, domain.ModelEntry{
					Name: m, Provider: ca.Name(), Actual: m, Enable: true,
				})
			}
		}
		if err := store.Save(st); err != nil {
			return nil, fmt.Errorf("保存 CodeArts 模型状态失败: %w", err)
		}
	}
	// 恢复面板动态添加的账号：state 中的凭据重新注入各 Provider（重启不丢账号）。
	for _, acc := range st.Accounts {
		if !acc.Enable || acc.Credential == "" || (acc.Provider == "codearts" && codearts.IsLoginCredentialReference(acc.Credential)) {
			continue
		}
		p, ok := reg.Get(acc.Provider)
		if !ok {
			continue
		}
		if acceptor, ok := p.(provider.CredentialAcceptor); ok {
			if _, err := acceptor.AddCredential(acc.Credential); err != nil {
				log.Printf("WARN 恢复账号 %s（%s）失败: %v", acc.Name, acc.ID, err)
			} else {
				log.Printf("已恢复账号 %s（%s/%s）", acc.Name, acc.Provider, acc.ID)
			}
		}
	}
	return &Application{
		Config:   cfg,
		Store:    store,
		State:    st,
		Registry: reg,
	}, nil
}

// hasModel 判断状态中是否已有该公开模型名。
func hasModel(st *domain.State, name string) bool {
	for _, m := range st.Models {
		if m.Name == name {
			return true
		}
	}
	return false
}

// Run 启动 HTTP 服务，直到 ctx 取消或服务器错误退出。
func (a *Application) Run(ctx context.Context) error {
	inf := inference.New(a.State, a.Config.APIKeys, a.Registry)
	inf.SetStore(a.Store)
	// 用量记录：按 Bearer key 计数（面板展示），带锁防并发。
	var usageMu sync.Mutex
	inf.SetUsageRecorder(func(apiKey string) {
		usageMu.Lock()
		defer usageMu.Unlock()
		for i := range a.State.APIKeys {
			if a.State.APIKeys[i].Key == apiKey {
				a.State.APIKeys[i].TotalRequests++
				a.State.APIKeys[i].LastUsedAt = time.Now().Format(time.RFC3339)
			}
		}
		if err := a.Store.Save(a.State); err != nil {
			log.Printf("WARN 保存密钥用量失败: %v", err)
		}
	})
	inferenceHandler, err := inf.Routes()
	if err != nil {
		return fmt.Errorf("创建推理路由失败: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"service":"all2api"}`))
	})
	mux.Handle("/v1/", inferenceHandler)
	// 管理 API（默认 admin 账号 + 密码登录，HttpOnly cookie 会话）。
	adminHandler := admin.New(a.State, a.Store, a.Config.AdminPassword)
	adminHandler.SetRegistry(a.Registry)
	if a.Config.AdminPassword == "" {
		// 自动生成的密码只在启动日志展示一次。
		log.Printf("未配置 admin_password，已自动生成管理员密码：admin / %s", adminHandler.Password())
	}
	adminMux, err := adminHandler.Routes()
	if err != nil {
		return fmt.Errorf("创建管理路由失败: %w", err)
	}
	mux.Handle("/api/admin/", adminMux)
	if codeartsProvider, ok := a.Registry.Get("codearts"); ok {
		if callback, ok := codeartsProvider.(provider.CodeArtsCallbackHandler); ok {
			mux.Handle("GET /oauth/callback", callback.CodeArtsOAuthCallback())
		}
	}
	// 管理前端静态页（embed dist；见 internal/webui）。
	mux.Handle("/", webui.Handler())

	srv := &http.Server{
		Addr:              a.Config.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 20 * time.Second,
		ReadTimeout:       a.Config.RequestTimeout.Duration,
		// 流式响应可能持续数分钟，不设 WriteTimeout。
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("all2api 已启动: http://%s/", a.Config.Listen)
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("关闭 HTTP 服务失败: %w", err)
		}
		return <-errCh
	case err := <-errCh:
		return err
	}
}
