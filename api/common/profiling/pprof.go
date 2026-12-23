package profiling

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"strconv"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/env"
)

const defaultPort = 6060

type startConfig struct {
	enabled bool
	port    int
}

// Start starts the optional loopback-only pprof server and returns its shutdown function.
func Start() func() {
	stop, err := start(startConfig{
		enabled: env.Bool("PPROF_ENABLED", false),
		port:    env.Int("PPROF_PORT", defaultPort),
	})
	if err != nil {
		logger.SysWarn(fmt.Sprintf("【性能诊断】pprof 监听启动失败：%v", err))
		return func() {}
	}
	return stop
}

func start(cfg startConfig) (func(), error) {
	if !cfg.enabled {
		return func() {}, nil
	}
	if cfg.port < 1 || cfg.port > 65535 {
		return nil, fmt.Errorf("PPROF_PORT 超出有效范围: %d", cfg.port)
	}

	addr := listenAddress(cfg.port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: newHandler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.SysWarn(fmt.Sprintf("【性能诊断】pprof 监听异常退出：%v", err))
		}
	}()
	logger.SysLogf("【性能诊断】pprof 已启用：仅监听本机 %s", addr)

	return func() {
		if err := server.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.SysWarn(fmt.Sprintf("【性能诊断】pprof 监听关闭失败：%v", err))
		}
	}, nil
}

func listenAddress(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	for _, name := range []string{"allocs", "block", "goroutine", "heap", "mutex", "threadcreate"} {
		mux.Handle("/debug/pprof/"+name, pprof.Handler(name))
	}
	return mux
}
