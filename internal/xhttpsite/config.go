package xhttpsite

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/xhttpsite/portal"
)

type Config struct {
	Domain   string  `json:"domain"`
	CertFile string  `json:"certFile"`
	KeyFile  string  `json:"keyFile"`
	Theme    string  `json:"theme"`
	Seed     string  `json:"seed"`
	Revision string  `json:"revision"`
	Routes   []Route `json:"routes"`
}

type Route struct {
	Path string `json:"path"`
	Port int    `json:"port"`
}

// Validate checks a site's configuration without opening a listening socket.
func Validate(cfg Config) error {
	if _, err := loadCertificate(cfg); err != nil {
		return err
	}
	if _, err := portal.New(cfg.Theme, cfg.Seed); err != nil {
		return fmt.Errorf("build XHTTP site portal: %w", err)
	}
	return nil
}

func loadCertificate(cfg Config) (*tls.Certificate, error) {
	if !validDomain(cfg.Domain) {
		return nil, fmt.Errorf("invalid site domain %q", cfg.Domain)
	}
	if !portal.ValidTheme(cfg.Theme) {
		return nil, fmt.Errorf("invalid site theme %q", cfg.Theme)
	}
	seen := make(map[string]struct{}, len(cfg.Routes))
	for _, route := range cfg.Routes {
		p := routePrefix(route.Path)
		if !validRoutePath(p) {
			return nil, fmt.Errorf("invalid XHTTP route path %q", route.Path)
		}
		if _, duplicate := seen[p]; duplicate {
			return nil, fmt.Errorf("duplicate XHTTP route path %q", route.Path)
		}
		seen[p] = struct{}{}
		if route.Port < 1 || route.Port > 65535 || route.Port == httpsPort {
			return nil, fmt.Errorf("invalid loopback HTTP port %d for route %q", route.Port, route.Path)
		}
	}
	for _, name := range []string{cfg.CertFile, cfg.KeyFile} {
		info, err := os.Stat(name)
		if err != nil || !filepath.IsAbs(name) || !info.Mode().IsRegular() || info.Size() > 4<<20 {
			return nil, fmt.Errorf("invalid TLS file %q", name)
		}
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load TLS key pair: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("parse TLS leaf certificate: %w", err)
	}
	if err := leaf.VerifyHostname(cfg.Domain); err != nil {
		return nil, fmt.Errorf("TLS certificate domain: %w", err)
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, fmt.Errorf("TLS certificate is outside its validity period (%s to %s)", leaf.NotBefore, leaf.NotAfter)
	}
	cert.Leaf = leaf
	return &cert, nil
}

func validDomain(domain string) bool {
	if len(domain) == 0 || len(domain) > 253 || !strings.Contains(domain, ".") || net.ParseIP(domain) != nil {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !isASCIILetterOrDigit(c) && c != '-' {
				return false
			}
		}
	}
	return true
}

func routePrefix(p string) string { return strings.TrimSuffix(p, "/") }

func validRoutePath(p string) bool {
	if len(p) < 2 || p[0] != '/' || path.Clean(p) != p {
		return false
	}
	for _, c := range p {
		if !isASCIILetterOrDigit(c) && !strings.ContainsRune("/_.~-", c) {
			return false
		}
	}
	return true
}

func isASCIILetterOrDigit(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
