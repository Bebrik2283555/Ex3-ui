package optimize

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/miekg/dns"
)

var benchmarkPublicResolvers = []string{
	"1.1.1.1", "1.0.0.1", "8.8.8.8", "8.8.4.4",
	"9.9.9.9", "149.112.112.112", "208.67.222.222", "208.67.220.220",
}

var benchmarkDomains = []string{
	"www.youtube.com", "i.ytimg.com", "www.wikipedia.org", "github.com", "www.cloudflare.com",
}

type DNSBenchmarkResolver struct {
	Resolver  string   `json:"resolver" example:"1.1.1.1"`
	Resolved  []string `json:"resolved"`
	AverageMs *float64 `json:"averageMs,omitempty" example:"21.4"`
}

type DNSBenchmarkResult struct {
	Domains     []string               `json:"domains"`
	Results     []DNSBenchmarkResolver `json:"results"`
	Recommended []string               `json:"recommended"`
}

func BenchmarkDNS(ctx context.Context) (DNSBenchmarkResult, error) {
	return benchmarkDNS(ctx, benchmarkPublicResolvers, benchmarkDomains, func(ctx context.Context, resolver, domain string) (time.Duration, bool) {
		return probeDNS(ctx, net.JoinHostPort(resolver, "53"), domain)
	})
}

func benchmarkDNS(ctx context.Context, resolvers, domains []string, probe func(context.Context, string, string) (time.Duration, bool)) (DNSBenchmarkResult, error) {
	result := DNSBenchmarkResult{
		Domains:     domains,
		Results:     make([]DNSBenchmarkResolver, len(resolvers)),
		Recommended: make([]string, 0, 2),
	}
	var group sync.WaitGroup
	for i, resolver := range resolvers {
		group.Go(func() {
			entry := DNSBenchmarkResolver{Resolver: resolver, Resolved: make([]string, 0, len(domains))}
			var elapsed time.Duration
			for _, domain := range domains {
				if ctx.Err() != nil {
					return
				}
				if duration, ok := probe(ctx, resolver, domain); ok {
					entry.Resolved = append(entry.Resolved, domain)
					elapsed += duration
				}
			}
			if count := len(entry.Resolved); count > 0 {
				average := float64(elapsed) / float64(time.Millisecond) / float64(count)
				entry.AverageMs = &average
			}
			result.Results[i] = entry
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return DNSBenchmarkResult{}, err
	}
	slices.SortStableFunc(result.Results, func(a, b DNSBenchmarkResolver) int {
		if coverage := cmp.Compare(len(b.Resolved), len(a.Resolved)); coverage != 0 {
			return coverage
		}
		if a.AverageMs == nil {
			return 0
		}
		return cmp.Compare(*a.AverageMs, *b.AverageMs)
	})
	for _, entry := range result.Results {
		if len(entry.Resolved) == 0 || len(result.Recommended) == 2 {
			break
		}
		result.Recommended = append(result.Recommended, entry.Resolver)
	}
	return result, nil
}

func probeDNS(ctx context.Context, address, domain string) (time.Duration, bool) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	query := new(dns.Msg)
	query.SetQuestion(dns.Fqdn(domain), dns.TypeA)
	started := time.Now()
	response, _, err := (&dns.Client{Net: "udp"}).ExchangeContext(ctx, query, address)
	if err == nil && response.Truncated {
		response, _, err = (&dns.Client{Net: "tcp"}).ExchangeContext(ctx, query, address)
	}
	if err != nil || response.Truncated || response.Rcode != dns.RcodeSuccess {
		return 0, false
	}
	for _, answer := range response.Answer {
		if record, ok := answer.(*dns.A); ok {
			addr, valid := netip.AddrFromSlice(record.A)
			addr = addr.Unmap()
			if valid && addr.IsGlobalUnicast() && !addr.IsPrivate() {
				return time.Since(started), true
			}
		}
	}
	return 0, false
}
