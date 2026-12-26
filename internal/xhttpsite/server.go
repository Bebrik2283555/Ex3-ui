package xhttpsite

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/xhttpsite/portal"
)

const httpsPort = 443

type site struct {
	config      Config
	certificate *tls.Certificate
	portal      http.Handler
	routes      []proxyRoute
	files       [3]os.FileInfo
}

type proxyRoute struct {
	prefix string
	proxy  http.Handler
}

// Run serves the standalone XHTTP site until a termination signal or config removal.
func Run(configPath string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	readyPath := configPath + ".ready"
	if err := os.Remove(readyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear XHTTP site readiness: %w", err)
	}
	transport := newLoopbackTransport()
	defer transport.CloseIdleConnections()
	initial, err := reloadSite(configPath, nil, transport)
	if err != nil {
		return err
	}
	var current atomic.Pointer[site]
	current.Store(initial)

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current.Load().ServeHTTP(w, r)
		}),
		Protocols:         protocols,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
				active := current.Load()
				if !strings.EqualFold(active.config.Domain, hello.ServerName) {
					return nil, errors.New("unrecognized TLS server name")
				}
				return active.certificate, nil
			},
		},
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(httpsPort))
	if err != nil {
		return fmt.Errorf("listen for XHTTP site: %w", err)
	}
	defer listener.Close()
	if err := os.WriteFile(readyPath, []byte(initial.config.Revision), 0o600); err != nil {
		return fmt.Errorf("write XHTTP site readiness: %w", err)
	}
	defer os.Remove(readyPath)
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ServeTLS(listener, "", "") }()

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var lastReloadError string
	for {
		select {
		case <-ctx.Done():
			return shutdown(server)
		case err := <-serveErr:
			return err
		case <-tick.C:
			old := current.Load()
			next, err := reloadSite(configPath, old, transport)
			if errors.Is(err, errConfigRemoved) {
				return shutdown(server)
			}
			if err == nil && next != old {
				current.Store(next)
				err = os.WriteFile(readyPath, []byte(next.config.Revision), 0o600)
				if err != nil {
					current.Store(old)
				}
			}
			if err == nil {
				lastReloadError = ""
			} else if err.Error() != lastReloadError {
				lastReloadError = err.Error()
				log.Printf("XHTTP site reload: %v", err)
			}
		}
	}
}

func shutdown(server *http.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		return server.Close()
	}
	return nil
}

var errConfigRemoved = errors.New("XHTTP site config removed")

func reloadSite(configPath string, previous *site, transport *http.Transport) (*site, error) {
	configInfo, err := os.Stat(configPath)
	if previous != nil && errors.Is(err, os.ErrNotExist) {
		return nil, errConfigRemoved
	}
	if err != nil {
		return nil, fmt.Errorf("stat XHTTP site config: %w", err)
	}
	var cfg Config
	configUnchanged := previous != nil && sameFile(configInfo, previous.files[0])
	if configUnchanged {
		cfg = previous.config
	} else {
		data, err := os.ReadFile(configPath)
		if err != nil {
			return nil, fmt.Errorf("read XHTTP site config: %w", err)
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("decode XHTTP site config: %w", err)
		}
	}
	files := [3]os.FileInfo{configInfo}
	for i, file := range []string{cfg.CertFile, cfg.KeyFile} {
		files[i+1], err = os.Stat(file)
		if err != nil {
			return nil, fmt.Errorf("stat XHTTP site TLS file %q: %w", file, err)
		}
	}
	if configUnchanged && sameFile(files[1], previous.files[1]) && sameFile(files[2], previous.files[2]) {
		return previous, nil
	}
	certificate, err := loadCertificate(cfg)
	if err != nil {
		return nil, err
	}
	active := &site{config: cfg, certificate: certificate, files: files}
	if previous != nil && cfg.Theme == previous.config.Theme && cfg.Seed == previous.config.Seed {
		active.portal = previous.portal
	} else {
		active.portal, err = portal.New(cfg.Theme, cfg.Seed)
		if err != nil {
			return nil, fmt.Errorf("build XHTTP site portal: %w", err)
		}
	}
	if configUnchanged {
		active.routes = previous.routes
	} else {
		for _, route := range cfg.Routes {
			active.routes = append(active.routes, proxyRoute{prefix: routePrefix(route.Path), proxy: newProxy(route.Port, transport)})
		}
		slices.SortStableFunc(active.routes, func(a, b proxyRoute) int { return len(b.prefix) - len(a.prefix) })
	}
	return active, nil
}

func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if unported, _, err := net.SplitHostPort(host); err == nil {
		host = unported
	}
	if !strings.EqualFold(host, s.config.Domain) || (r.TLS != nil && !strings.EqualFold(r.TLS.ServerName, s.config.Domain)) {
		http.Error(w, http.StatusText(http.StatusMisdirectedRequest), http.StatusMisdirectedRequest)
		return
	}
	for _, route := range s.routes {
		if r.URL.Path == route.prefix || strings.HasPrefix(r.URL.Path, route.prefix+"/") {
			if r.ProtoMajor == 1 {
				_ = http.NewResponseController(w).EnableFullDuplex()
			}
			route.proxy.ServeHTTP(w, r)
			return
		}
	}
	s.portal.ServeHTTP(w, r)
}

func newLoopbackTransport() *http.Transport {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Transport{
		Protocols:          protocols,
		DialContext:        (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		DisableCompression: true,
		MaxIdleConns:       32,
		IdleConnTimeout:    90 * time.Second,
	}
}

func newProxy(port int, transport *http.Transport) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			for header := range r.Out.Header {
				if strings.HasPrefix(strings.ToLower(header), "x-forwarded-") {
					delete(r.Out.Header, header)
				}
			}
		},
	}
}
