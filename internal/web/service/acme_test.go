package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIssueCertificateReusesExistingPair(t *testing.T) {
	const domain = "example.com"
	root := t.TempDir()
	t.Setenv("HOME", root)
	certFile := filepath.Join(root, domain, "fullchain.pem")
	keyFile := filepath.Join(root, domain, "privkey.pem")
	now := time.Now()
	writeDomainTestKeyPair(t, certFile, keyFile, domain, now.Add(-time.Hour), now.Add(time.Hour))
	got, err := (&ServerService{}).issueCertificate("  EXAMPLE.COM ", root)
	if err != nil {
		t.Fatal(err)
	}
	if got["reused"] != true || got["certFile"] != certFile || got["keyFile"] != keyFile || got["domain"] != domain {
		t.Fatalf("issueCertificate = %v, want reuse of %q and %q", got, certFile, keyFile)
	}
}

func TestValidDomainCertPair(t *testing.T) {
	const domain = "proxy.example.com"
	now := time.Now().UTC().Truncate(time.Second)
	cases := []struct {
		name       string
		dnsName    string
		start, end time.Duration
		want       bool
	}{
		{name: "exact domain", dnsName: domain, start: -time.Hour, end: time.Hour, want: true},
		{name: "wildcard domain", dnsName: "*.example.com", start: -time.Hour, end: time.Hour, want: true},
		{name: "other domain", dnsName: "other.example.com", start: -time.Hour, end: time.Hour},
		{name: "expired", dnsName: domain, start: -time.Hour, end: -time.Minute},
		{name: "not yet valid", dnsName: domain, start: time.Minute, end: time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
			writeDomainTestKeyPair(t, certFile, keyFile, tc.dnsName, now.Add(tc.start), now.Add(tc.end))
			if got := validDomainCertPair(certFile, keyFile, domain, now); got != tc.want {
				t.Fatalf("validDomainCertPair = %v, want %v", got, tc.want)
			}
		})
	}

	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	otherCert, otherKey := filepath.Join(dir, "other-cert.pem"), filepath.Join(dir, "other-key.pem")
	writeDomainTestKeyPair(t, certFile, keyFile, domain, now.Add(-time.Hour), now.Add(time.Hour))
	writeDomainTestKeyPair(t, otherCert, otherKey, domain, now.Add(-time.Hour), now.Add(time.Hour))
	if validDomainCertPair(certFile, otherKey, domain, now) {
		t.Error("accepted mismatched key")
	}
	if validDomainCertPair(certFile, filepath.Join(dir, "missing.pem"), domain, now) {
		t.Error("accepted missing key")
	}
}

func writeDomainTestKeyPair(t *testing.T, certFile, keyFile, domain string, start, end time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{domain},
		NotBefore:    start,
		NotAfter:     end,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(certFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The issuance HTTP request must answer before the panel restart acme.sh
// triggers, otherwise the browser reports "Failed to fetch" for a good cert.
func TestCertReloadCommandDefersRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell and nohup")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "restarted")
	fakeSystemctl := "#!/bin/sh\nprintf x > \"" + marker + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(fakeSystemctl), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", "-c", certReloadCommand())
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	start := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("run reload command: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("reload command blocked the caller for %v, want an immediate return", elapsed)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("restart ran before the response could be written (marker err = %v)", err)
	}

	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("deferred reload never ran")
}

func TestAcmeCommandErrorIncludesOutput(t *testing.T) {
	err := acmeCommandError("acme issue failed", errors.New("exit status 1"), []byte("HTTP-01 challenge failed"))
	msg := err.Error()
	if !strings.Contains(msg, "exit status 1") || !strings.Contains(msg, "HTTP-01 challenge failed") {
		t.Fatalf("error = %q, want exit status and acme output", msg)
	}
}

func TestValidateDomainName(t *testing.T) {
	valid := []string{
		"x5media.ru",
		"sub.example.co.uk",
		"xn--80akhbykjv.xn--p1ai",
		"a.example",
	}
	for _, d := range valid {
		if err := ValidateDomainName(d); err != nil {
			t.Errorf("ValidateDomainName(%q) = %v, want nil", d, err)
		}
	}
	invalid := []string{
		"",
		"1.2.3.4",
		"2001:db8::1",
		"http://x5media.ru",
		"x5media.ru:443",
		"*.x5media.ru",
		"-x5media.ru",
		"x5media.ru-",
		"x5media..ru",
		"x5media.ru/",
		"x5 media.ru",
		"X5MEDIA.RU:" + strings.Repeat("a", 400),
	}
	for _, d := range invalid {
		if err := ValidateDomainName(d); err == nil {
			t.Errorf("ValidateDomainName(%q) = nil, want error", d)
		}
	}
}

func TestAnyIPMatches(t *testing.T) {
	cases := []struct {
		name     string
		resolved []string
		v4, v6   string
		want     bool
	}{
		{name: "matches v4", resolved: []string{"203.0.113.5", "203.0.113.6"}, v4: "203.0.113.6", want: true},
		{name: "matches v6", resolved: []string{"2001:db8::1"}, v6: "2001:db8::1", want: true},
		{name: "no match", resolved: []string{"203.0.113.7"}, v4: "203.0.113.6", want: false},
		{name: "empty resolved", resolved: nil, v4: "203.0.113.6", want: false},
		{name: "N/A v4 never matches", resolved: []string{"N/A"}, v4: "N/A", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := anyIPMatches(tc.resolved, tc.v4, tc.v6); got != tc.want {
				t.Errorf("anyIPMatches(%v, %q, %q) = %v, want %v", tc.resolved, tc.v4, tc.v6, got, tc.want)
			}
		})
	}
}

func TestAcmeDomainFromCertFile(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{path: "/root/cert/example.com/fullchain.pem", want: "example.com"},
		{path: "/root/cert/example.com/privkey.pem", want: "example.com"},
		{path: "/etc/x-ui/selfsigned.pem", want: ""},
		{path: "/root/cert/1.2.3.4/fullchain.pem", want: ""},
		{path: "/root/cert/fullchain.pem", want: ""},
		{path: "", want: ""},
	}
	for _, tc := range cases {
		if got := acmeDomainFromCertFile(tc.path); got != tc.want {
			t.Errorf("acmeDomainFromCertFile(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestAcmeEnvOverridesStaleHome(t *testing.T) {
	orig := os.Environ()
	t.Cleanup(func() {
		os.Clearenv()
		for _, e := range orig {
			_ = os.Setenv(e[:strings.Index(e, "=")], e[strings.Index(e, "=")+1:])
		}
	})
	os.Clearenv()
	_ = os.Setenv("HOME", "")
	_ = os.Setenv("LE_WORKING_DIR", "/stale")
	_ = os.Setenv("PATH", "/usr/bin")
	env := acmeEnv("/root")
	var home, workDir, path string
	homeCount, staleHome, staleWork := 0, 0, 0
	for _, e := range env {
		switch {
		case strings.HasPrefix(e, "HOME="):
			home = strings.TrimPrefix(e, "HOME=")
			homeCount++
		case strings.HasPrefix(e, "LE_WORKING_DIR="):
			workDir = strings.TrimPrefix(e, "LE_WORKING_DIR=")
		case e == "HOME=":
			staleHome++
		case e == "LE_WORKING_DIR=/stale":
			staleWork++
		case strings.HasPrefix(e, "PATH="):
			path = e
		}
	}
	if home != "/root" || homeCount != 1 {
		t.Errorf("HOME = %q (count %d), want /root exactly once", home, homeCount)
	}
	if workDir != filepath.Join("/root", ".acme.sh") {
		t.Errorf("LE_WORKING_DIR = %q, want %q", workDir, filepath.Join("/root", ".acme.sh"))
	}
	if staleHome != 0 || staleWork != 0 {
		t.Errorf("stale entries survived: HOME=%d LE_WORKING_DIR=/stale=%d", staleHome, staleWork)
	}
	if path == "" {
		t.Error("PATH missing from env")
	}
}

func TestAcmeHomeIgnoresEmptyHome(t *testing.T) {
	orig := os.Environ()
	t.Cleanup(func() {
		os.Clearenv()
		for _, e := range orig {
			_ = os.Setenv(e[:strings.Index(e, "=")], e[strings.Index(e, "=")+1:])
		}
	})
	os.Clearenv()
	_ = os.Setenv("HOME", "")
	if h := acmeHome(); h == "" {
		t.Error("acmeHome returned empty string with HOME unset")
	}
	_ = os.Setenv("HOME", "/custom")
	if h := acmeHome(); h != "/custom" {
		t.Errorf("acmeHome = %q, want /custom", h)
	}
}

func TestCertPairExists(t *testing.T) {
	dir := t.TempDir()
	if certPairExists(dir) {
		t.Error("empty dir reported as having a cert pair")
	}
	if err := os.WriteFile(filepath.Join(dir, "fullchain.pem"), []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if certPairExists(dir) {
		t.Error("dir with only fullchain.pem reported as pair")
	}
	if err := os.WriteFile(filepath.Join(dir, "privkey.pem"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !certPairExists(dir) {
		t.Error("dir with both files not reported as pair")
	}
	if certPairExists(filepath.Join(dir, "missing")) {
		t.Error("missing dir reported as pair")
	}
}

func TestAcmeCertPathsFromStreamSettings(t *testing.T) {
	json := `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"example.com","certificates":[
		{"useFile":true,"certificateFile":"/root/cert/example.com/fullchain.pem","keyFile":"/root/cert/example.com/privkey.pem"},
		{"useFile":true,"certificateFile":"/etc/x-ui/custom.pem","keyFile":"/etc/x-ui/custom.key"}
	]}}`
	got := acmeCertPathsFromStreamSettings(json)
	want := []string{"example.com"}
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("acmeCertPathsFromStreamSettings = %v, want %v", got, want)
	}
	for _, transport := range []string{`"network":"xhttp"`, `"method":"splithttp","network":"tcp"`} {
		xhttp := strings.Replace(json, `"network":"tcp"`, transport, 1)
		if got := acmeCertPathsFromStreamSettings(xhttp); got != nil {
			t.Errorf("acmeCertPathsFromStreamSettings(%s) = %v, want nil", transport, got)
		}
	}
	if got := acmeCertPathsFromStreamSettings(`{"network":"tcp"}`); got != nil {
		t.Errorf("acmeCertPathsFromStreamSettings(no tls) = %v, want nil", got)
	}
	if got := acmeCertPathsFromStreamSettings("not json"); got != nil {
		t.Errorf("acmeCertPathsFromStreamSettings(bad json) = %v, want nil", got)
	}
}
