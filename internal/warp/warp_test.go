package warp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// warp.env is sourced by the watchdog with ".", so the value must survive a
// shell as a literal: double quotes would still expand $(...) and backticks.
func TestShellQuoteNeutralizesExpansion(t *testing.T) {
	got := shellQuote("https://example.test/$(id)")
	if strings.ContainsAny(got[1:len(got)-1], "\"`") {
		t.Fatalf("shellQuote = %q, want no double quotes or backticks", got)
	}
	if !strings.HasPrefix(got, "'") || !strings.HasSuffix(got, "'") {
		t.Fatalf("shellQuote = %q, want single-quoted value", got)
	}
	if got != `'https://example.test/$(id)'` {
		t.Fatalf("shellQuote = %q", got)
	}
	if escaped := shellQuote("a'b"); escaped != `'a'\''b'` {
		t.Fatalf("shellQuote with a quote = %q", escaped)
	}
}

func TestValidateCheckURL(t *testing.T) {
	for _, raw := range []string{"https://api.telegram.org/", "http://example.test:8080/health"} {
		if err := validateCheckURL(raw); err != nil {
			t.Fatalf("validateCheckURL(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{
		"",
		"api.telegram.org",
		"ftp://example.test/",
		"https://",
		"https://example.test/\nAUTO_ROTATE=0",
		"https://example.test/\x00",
	} {
		if err := validateCheckURL(raw); err == nil {
			t.Fatalf("validateCheckURL(%q) accepted an unsafe value", raw)
		}
	}
}

func TestInstallScriptIPv4OnlyAndSafeReconnect(t *testing.T) {
	script := string(installScript)
	for _, forbidden := range []string{
		"--on-disconnect",
		"--ipv6",
		"ip -6",
		"ip6tables",
		"FAMILY_FILE",
		"H2_V6",
		"V6_FAIL",
		": > /run/warp-breakout-ips",
		"|| echo \"000 999\"",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("warp-usque.sh must not contain %q", forbidden)
		}
	}
	for _, required := range []string{
		"--no-tunnel-ipv6",
		"\"not pollable\"",
		"EP_POOL=",
		"H2_SNI=",
		"tlsmlkem=0",
		"endpoint_v4",
		"endpoint_h2_v4",
		"/run/warp-breakout-ips",
		"/run/warp-egress-tries",
		"/run/warp-egress-ok",
		"generate_204",
		"t.me/s/telegram",
		"149.154.175.53",
		"149.154.167.50",
		"149.154.167.91",
		"91.108.56.130",
		"162.159.199.3",
		"wait_runner_settled",
		"StartLimitIntervalSec=0",
		"ExecStopPost=/bin/sh -c '/etc/usque/down.sh",
		"warp-preflight.sh",
		"Connected to MASQUE server",
		"speed.cloudflare.com",
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("warp-usque.sh missing expected %q", required)
		}
	}
}

func TestWarpUninstallCoversInstalledFiles(t *testing.T) {
	cli, err := os.ReadFile(filepath.Join("..", "..", "x-ui.sh"))
	if err != nil {
		t.Fatal(err)
	}
	_, uninstall, ok := strings.Cut(string(cli), "\nuninstall() {")
	if !ok {
		t.Fatal("missing CLI uninstall function")
	}
	uninstall, _, _ = strings.Cut(uninstall, "\n}")
	routeCleanup := strings.Index(uninstall, `ip -4 route del "$warp_ip/32"`)
	if routeCleanup < 0 || routeCleanup > strings.Index(uninstall, "rm -rf /etc/usque") ||
		routeCleanup > strings.Index(uninstall, "rm -f /run/warp-watch.state") {
		t.Error("CLI must clean up WARP routes before deleting endpoint and route state")
	}
	removed := make(map[string]bool)
	for line := range strings.SplitSeq(strings.ReplaceAll(uninstall, "\\\n", " "), "\n") {
		if paths, ok := strings.CutPrefix(strings.TrimSpace(line), "rm -f "); ok {
			for _, path := range strings.Fields(paths) {
				removed[path] = true
			}
		}
	}

	// Exercise the actual file cleanup against the fixed paths used by the installer.
	root := t.TempDir()
	fixed := regexp.MustCompile(`/(?:run|usr/local/bin|var/log)/(?:warp-[a-z0-9.-]+|usque)`)
	paths := map[string]bool{
		rotateStamp: true, installLog: true, watchLog + ".tmp": true,
		"/run/warp-tls.ok.tmp": true, "/run/warp-endpoint.fail.tmp": true,
	}
	for _, path := range fixed.FindAllString(string(installScript), -1) {
		// Skip mktemp directory prefixes such as /run/warp-dc.XXXXXX.
		if !strings.HasSuffix(path, ".") {
			paths[path] = true
		}
	}
	for path := range paths {
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if !removed[path] {
			t.Errorf("x-ui uninstall misses %s", path)
		}
	}
	unrelated := filepath.Join(root, "var/log/warp-relay.log")
	if err := os.WriteFile(unrelated, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	removeWarpFiles(root)
	removeWarpFiles(root)
	for path := range paths {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Errorf("WARP uninstall left %s: %v", path, err)
		}
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated log: %v", err)
	}
}
