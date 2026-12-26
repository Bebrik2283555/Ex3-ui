package dnsresolver

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestAvailabilityChecksDNSReplyWithoutResolvingSites(t *testing.T) {
	listen := func(wrongID bool) string {
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		go func() {
			buf := make([]byte, 512)
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if msg.Unpack(buf[:n]) != nil || len(msg.Questions) != 1 ||
				msg.Questions[0].Type != dnsmessage.TypeNS || msg.Questions[0].Name.String() != "." {
				return
			}
			msg.Response = true
			msg.RCode = dnsmessage.RCodeRefused
			if wrongID {
				msg.ID++
			}
			reply, _ := msg.Pack()
			_, _ = conn.WriteTo(reply, addr)
		}()
		return conn.LocalAddr().String()
	}
	servers := []string{listen(false), listen(true)}
	got, err := CheckAvailability(t.Context(), servers)
	if err != nil || len(got) != 2 || got[0].Server != servers[0] || !got[0].Success || got[1].Success {
		t.Fatalf("results = %+v, err = %v", got, err)
	}
}

func TestPoolRanksCoverageAndFillsGaps(t *testing.T) {
	servers := []string{"fast", "broad", "slow"}
	domains := []string{"a", "b", "c", "missing"}
	rows, scores := compare(t.Context(), servers, domains, func(_ context.Context, server, domain string) (probe, error) {
		if domain == "missing" || (server == "fast") != (domain == "c") {
			return probe{}, errors.New("failed verification")
		}
		return probe{IP: "8.8.8.8", Latency: map[string]time.Duration{"fast": time.Millisecond, "broad": 2 * time.Millisecond, "slow": 5 * time.Millisecond}[server]}, nil
	})
	if scores[0].Server != "broad" || scores[0].Verified != 2 || scores[0].Selected != 2 || scores[1].Server != "slow" || scores[1].Selected != 0 || scores[2].Selected != 1 {
		t.Fatalf("unexpected scores %+v", scores)
	}
	if rows[0].server != "broad" || rows[1].server != "broad" || rows[2].server != "fast" || rows[3].err == nil {
		t.Fatalf("unexpected selection: %+v", rows)
	}
}

func TestPoolCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rows, scores := compare(ctx, []string{"server"}, []string{"a", "b"}, func(context.Context, string, string) (probe, error) {
		t.Error("lookup after cancellation")
		return probe{}, nil
	})
	if scores[0].Verified != 0 || !errors.Is(rows[0].err, context.Canceled) {
		t.Fatalf("unexpected results: %v %v", rows, scores)
	}
}

func TestCleanPoolDomains(t *testing.T) {
	got, err := cleanDomains([]string{"  EXAMPLE.org ", "", "# disabled", "example.org"})
	if err != nil || !slices.Equal(got, []string{"example.org"}) {
		t.Fatalf("unexpected domains %v: %v", got, err)
	}
	if _, err := cleanDomains([]string{"bad host"}); err == nil {
		t.Fatal("invalid domain accepted")
	}
}

func TestNormalizePool(t *testing.T) {
	got, err := normalizeServers([]string{" 1.1.1.1 ", "1.1.1.1", defaultDnsServer, "127.0.0.1:5353"})
	if err != nil || !slices.Equal(got, []string{"1.1.1.1", defaultDnsServer, "127.0.0.1:5353"}) {
		t.Fatalf("servers %v, err %v", got, err)
	}
	for group, servers := range presets {
		if normalized, err := normalizeServers(servers); err != nil || !slices.Equal(normalized, servers) {
			t.Errorf("invalid %s presets: %v, %v", group, normalized, err)
		}
	}
	eight := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "192.0.2.6", "192.0.2.7", "192.0.2.8"}
	if _, err := normalizeServers(eight); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{}, {"  "}, {"ftp://foo"}, {"https://a:b@dns.example"}, {"bad host"}, {"8.8.8.8:0"}, append(eight, "192.0.2.9")} {
		if _, err := normalizeServers(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
