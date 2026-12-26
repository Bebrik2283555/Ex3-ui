package optimize

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestDNSBenchmarkRecommendsCoverageBeforeLatency(t *testing.T) {
	domains := []string{"www.youtube.com", "www.wikipedia.org", "github.com"}
	probe := func(_ context.Context, resolver, domain string) (time.Duration, bool) {
		switch resolver {
		case "slower-full":
			return 60 * time.Millisecond, true
		case "faster-full":
			return 20 * time.Millisecond, true
		case "fast-partial":
			return time.Millisecond, domain != "www.youtube.com"
		default:
			return 0, false
		}
	}
	resolvers := []string{"unavailable", "fast-partial", "slower-full", "faster-full"}
	result, err := benchmarkDNS(t.Context(), resolvers, domains, probe)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"faster-full", "slower-full"}; !slices.Equal(result.Recommended, want) {
		t.Fatalf("recommended %v, want %v", result.Recommended, want)
	}
	partial := result.Results[2]
	if partial.Resolver != "fast-partial" || !slices.Equal(partial.Resolved, domains[1:]) ||
		partial.AverageMs == nil || *partial.AverageMs != 1 {
		t.Fatalf("partial resolver result = %+v", partial)
	}
	failed := result.Results[3]
	if failed.Resolver != "unavailable" || len(failed.Resolved) != 0 || failed.AverageMs != nil {
		t.Fatalf("unavailable resolver result = %+v", failed)
	}
}

func TestDNSBenchmarkExcludesFailedResolversFromRecommendation(t *testing.T) {
	result, err := benchmarkDNS(t.Context(), []string{"unavailable", "working"}, []string{"www.youtube.com"},
		func(_ context.Context, resolver, _ string) (time.Duration, bool) {
			return time.Millisecond, resolver == "working"
		})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"working"}; !slices.Equal(result.Recommended, want) {
		t.Fatalf("recommended %v, want %v", result.Recommended, want)
	}
}

func TestDNSBenchmarkProbesTheSpecifiedResolver(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	started := make(chan struct{})
	server := &dns.Server{
		PacketConn:        conn,
		NotifyStartedFunc: func() { close(started) },
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, request *dns.Msg) {
			reply := new(dns.Msg).SetReply(request)
			question := request.Question[0]
			switch question.Name {
			case "www.youtube.com.":
				reply.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: question.Name, Rrtype: dns.TypeA, Class: dns.ClassINET},
					A:   net.IPv4(142, 250, 191, 110),
				}}
			default:
				reply.Rcode = dns.RcodeNameError
			}
			_ = w.WriteMsg(reply)
		}),
	}
	stopped := make(chan error, 1)
	go func() { stopped <- server.ActivateAndServe() }()
	select {
	case <-started:
	case err := <-stopped:
		t.Fatalf("start test DNS resolver: %v", err)
	}
	t.Cleanup(func() {
		_ = server.Shutdown()
		if err := <-stopped; err != nil {
			t.Errorf("test DNS resolver: %v", err)
		}
	})
	if _, ok := probeDNS(t.Context(), conn.LocalAddr().String(), "www.youtube.com"); !ok {
		t.Fatal("benchmark did not use the resolver's YouTube answer")
	}
	if _, ok := probeDNS(t.Context(), conn.LocalAddr().String(), "github.com"); ok {
		t.Fatal("benchmark counted NXDOMAIN as resolved")
	}
}
