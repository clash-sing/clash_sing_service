package interval

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/kardianos/service"
)

type API struct {
	mu      sync.Mutex
	srv     service.Service
	config  *Config
	server  *http.Server
	singbox *singbox
}

type apiHandler struct {
	srv     service.Service
	config  *Config
	mux     *http.ServeMux
	singbox *singbox
}

func NewAPI(srv service.Service, config *Config) *API {
	a := &API{srv: srv, config: config}
	return a
}

// getListener 只监听回环地址：控制接口的调用方（App 与本程序的 CLI）都在本机、
// 都经 127.0.0.1:<port> 连接，没有理由让其他网络上的主机访问到它
func (a *API) getListener() (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:0")
}
func (a *API) Start() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	singbox, err := newSingbox(a.config)
	if err != nil {
		return err
	}
	a.singbox = singbox

	a.server = &http.Server{
		Handler: newAPIHandler(a.srv, a.config, a.singbox),
	}

	listener, err := a.getListener()
	if err != nil {
		return err
	}
	a.config.Port = listener.Addr().(*net.TCPAddr).Port
	go a.server.Serve(listener)
	return nil
}
func (a *API) Stop() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.singbox.stop(); err != nil {
		// 服务关停不因内核停止失败而中止：helper 进程退出后 Job Object 会兜底结束内核（#19）
		log.Println("[HELPER WARNING] api stop singbox failed:", err)
	}
	if a.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.server.Shutdown(ctx); err != nil {
			return err
		}
		a.server = nil
	}
	return nil
}

func newAPIHandler(srv service.Service, config *Config, singbox *singbox) *apiHandler {
	handler := &apiHandler{srv: srv, config: config, mux: http.NewServeMux(), singbox: singbox}
	handler.init()
	return handler
}
func (a *apiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mux.ServeHTTP(w, r)
}
func (a *apiHandler) init() {
	a.mux.HandleFunc("/", a.hWellcome)
	a.mux.HandleFunc("/start", a.hStart)
	a.mux.HandleFunc("/stop", a.hStop)
	a.mux.HandleFunc("/restart", a.hRestart)
	a.mux.HandleFunc("/status", a.hStatus)
	a.mux.HandleFunc("/shutdown", a.hShutdown)
}

func (a *apiHandler) hWellcome(w http.ResponseWriter, r *http.Request) {
	a.success(w, "wellcome")
}
func (a *apiHandler) hStart(w http.ResponseWriter, r *http.Request) {
	if err := a.singbox.start(); err != nil {
		a.error(w, fmt.Errorf(`start failed: %s`, err.Error()))
		return
	}
	a.success(w, "success")
}
func (a *apiHandler) hStop(w http.ResponseWriter, r *http.Request) {
	if err := a.singbox.stop(); err != nil {
		a.error(w, fmt.Errorf(`stop failed: %s`, err.Error()))
		return
	}
	a.success(w, "success")
}
func (a *apiHandler) hRestart(w http.ResponseWriter, r *http.Request) {
	if err := a.singbox.restart(); err != nil {
		a.error(w, fmt.Errorf(`restart failed: %s`, err.Error()))
		return
	}
	a.success(w, "success")
}
func (a *apiHandler) hStatus(w http.ResponseWriter, r *http.Request) {
	status := "running"
	if running := a.singbox.isRunning(); !running {
		status = "stopped"
	}
	a.success(w, status)
}
func (a *apiHandler) hShutdown(w http.ResponseWriter, r *http.Request) {
	if err := a.singbox.stop(); err != nil {
		log.Println("Helper shutdown do stop singbox failed:", err)
	}
	go func() {
		if err := a.srv.Stop(); err != nil {
			log.Println("Helper shutdown do stop failed:", err)
		}
	}()
}

func (a *apiHandler) error(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	if err == nil {
		json.NewEncoder(w).Encode(nil)
	} else {
		json.NewEncoder(w).Encode(err.Error())
	}
}
func (a *apiHandler) success(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(data)
}
