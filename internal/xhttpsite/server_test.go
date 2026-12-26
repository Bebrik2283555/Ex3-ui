package xhttpsite

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSiteProxiesExactPathPrefixesWithoutRewritingRequest(t *testing.T) {
	type forwardedRequest struct {
		uri, host, body string
		proto           int
		headers         http.Header
	}
	requests := make(chan forwardedRequest, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- forwardedRequest{r.RequestURI, r.Host, string(body), r.ProtoMajor, r.Header.Clone()}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("upstream"))
	}))
	defer upstream.Close()
	_, rawPort, _ := net.SplitHostPort(upstream.Listener.Addr().String())
	port, _ := strconv.Atoi(rawPort)
	transport := newLoopbackTransport()
	defer transport.CloseIdleConnections()
	active := &site{
		config: Config{Domain: "example.test"},
		routes: []proxyRoute{{prefix: "/proxy", proxy: newProxy(port, transport)}},
		portal: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("portal"))
		}),
	}
	for _, test := range []struct {
		name, host, path, body string
		code                   int
	}{
		{"proxy root", "Example.Test:443", "/proxy/", "upstream", http.StatusCreated},
		{"proxy session", "example.test", "/proxy/session%2Fpart/1?a=2&a=3&space=%20", "upstream", http.StatusCreated},
		{"portal", "example.test", "/proxying", "portal", http.StatusOK},
		{"foreign domain", "other.test", "/proxy/session", "Misdirected Request\n", http.StatusMisdirectedRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader("payload"))
			request.Host = test.host
			request.Header.Set("Forwarded", "for=192.0.2.8")
			request.Header.Set("X-Forwarded-For", "192.0.2.8")
			request.Header.Set("X-Forwarded-Prefix", "/fake")
			recorder := httptest.NewRecorder()
			active.ServeHTTP(recorder, request)
			if recorder.Code != test.code || recorder.Body.String() != test.body {
				t.Fatalf("response: %d %q, want %d %q", recorder.Code, recorder.Body.String(), test.code, test.body)
			}
			select {
			case received := <-requests:
				if test.code != http.StatusCreated || received.uri != test.path || received.host != test.host || received.body != "payload" || received.proto != 1 {
					t.Fatalf("unexpected upstream request: %+v", received)
				}
				for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Prefix"} {
					if value := received.headers.Get(name); value != "" {
						t.Fatalf("untrusted header %s reached upstream: %q", name, value)
					}
				}
			default:
				if test.code == http.StatusCreated {
					t.Fatal("request did not reach upstream")
				}
			}
		})
	}
}

func TestReloadSiteDetectsAtomicConfigReplacementAndCertificateRenewal(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		Domain: "example.test", Theme: "cinema", Seed: "0102", Revision: "before",
		CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem"),
		Routes: []Route{{Path: "/xhttp/", Port: 40001}},
	}
	now := time.Now()
	writeCertificate(t, cfg, 1, now.Add(-time.Hour), now.Add(time.Hour))
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Domain = "different.test" },
		func(c *Config) { c.Domain = "127.0.0.1" },
		func(c *Config) { c.Theme = "unknown" },
		func(c *Config) { c.Seed = "bad seed" },
		func(c *Config) { c.Routes = []Route{{Path: "/", Port: 40001}} },
		func(c *Config) { c.Routes = []Route{{Path: "/xhttp", Port: 443}} },
		func(c *Config) { c.Routes = []Route{{Path: "/xhttp/", Port: 40001}, {Path: "/xhttp", Port: 40002}} },
	} {
		invalid := cfg
		change(&invalid)
		if err := Validate(invalid); err == nil {
			t.Fatalf("Validate passed for %+v", invalid)
		}
	}
	configPath := filepath.Join(dir, "site.json")
	replace := func() {
		t.Helper()
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		staged := configPath + ".new"
		if err := os.WriteFile(staged, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(staged, configPath); err != nil {
			t.Fatal(err)
		}
	}
	replace()
	transport := newLoopbackTransport()
	defer transport.CloseIdleConnections()
	initial, err := reloadSite(configPath, nil, transport)
	if err != nil {
		t.Fatal(err)
	}
	if current, err := reloadSite(configPath, initial, transport); err != nil || current != initial {
		t.Fatalf("unchanged config rebuilt: %v", err)
	}
	cfg.Revision = "after"
	cfg.Routes = append(cfg.Routes, Route{Path: "/xhttp/extra", Port: 40002})
	replace()
	updated, err := reloadSite(configPath, initial, transport)
	if err != nil {
		t.Fatal(err)
	}
	if updated.config.Revision != "after" || len(updated.routes) != 2 || updated.routes[0].prefix != "/xhttp/extra" || updated.portal != initial.portal {
		t.Fatalf("route reload did not retain the portal and prefer the longest prefix: %+v", updated.config)
	}
	writeCertificate(t, cfg, 2, now.Add(-time.Hour), now.Add(2*time.Hour))
	if err := os.Chtimes(cfg.CertFile, now, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	renewed, err := reloadSite(configPath, updated, transport)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.certificate.Leaf.SerialNumber.Int64() != 2 || renewed.portal != updated.portal {
		t.Fatal("certificate renewal did not load the new leaf and retain the existing portal")
	}
	writeCertificate(t, cfg, 3, now.Add(-2*time.Hour), now.Add(-time.Hour))
	if err := Validate(cfg); err == nil {
		t.Fatal("Validate accepted an expired certificate")
	}
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if _, err := reloadSite(configPath, renewed, transport); !errors.Is(err, errConfigRemoved) {
		t.Fatalf("removed config returned %v, want %v", err, errConfigRemoved)
	}
}

func writeCertificate(t *testing.T, cfg Config, serial int64, before, after time.Time) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{cfg.Domain}, NotBefore: before, NotAfter: after}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.CertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600); err != nil {
		t.Fatal(err)
	}
}
