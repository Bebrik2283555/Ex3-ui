package warp

import (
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
