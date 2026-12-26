package dnsresolver

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Presets are candidates only. Their availability depends on the server's network.
var presets = map[string][]string{
	"doh": {
		defaultDnsServer,
		"https://dns.geodema.love/dns-query",
		"https://free.pereval.top/dns-query",
		"https://d.webshiftvpn.ru/dns-query",
	},
	"udp": {"179.254.166.171", "164.5.224.81", "2.27.169.10", "2.27.169.11", "153.80.200.170"},
}

type ServerScore struct {
	Server    string `json:"server"`
	Verified  int    `json:"verified"`
	Total     int    `json:"total"`
	Selected  int    `json:"selected"`
	LatencyMs int64  `json:"latencyMs"`
}

// CheckAvailability only requires a matching DNS reply. Even a refusal
// demonstrates reachability, while domain coverage is measured by Compare.
func CheckAvailability(ctx context.Context, values []string) ([]DnsTestResult, error) {
	servers, err := normalizeServers(values)
	if err != nil {
		return nil, err
	}
	results := make([]DnsTestResult, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		wg.Go(func() {
			probeCtx, cancel := context.WithTimeout(ctx, dnsQueryTimeout)
			defer cancel()
			query := buildDnsQuery(".")
			query.Questions[0].Type = dnsmessage.TypeNS
			start := time.Now()
			data, err := exchange(probeCtx, server, query)
			result := DnsTestResult{Server: server, LatencyMs: time.Since(start).Milliseconds()}
			var reply dnsmessage.Message
			result.Success = err == nil && reply.Unpack(data) == nil && reply.Response &&
				reply.ID == query.ID && slices.Equal(reply.Questions, query.Questions)
			results[i] = result
		})
	}
	wg.Wait()
	return results, ctx.Err()
}

func normalizeServers(values []string) ([]string, error) {
	var servers []string
	for _, raw := range values {
		s := strings.TrimSpace(raw)
		if s == "" || slices.Contains(servers, s) {
			continue
		}
		if len(servers) >= 8 || len(s) > 1024 {
			return nil, fmt.Errorf("expected up to eight DNS servers")
		}
		if _, err := netip.ParseAddr(s); err != nil {
			if ap, e := netip.ParseAddrPort(s); e != nil || ap.Port() == 0 {
				u, e := url.Parse(s)
				if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
					return nil, fmt.Errorf("expected a DNS IP address or HTTPS URL")
				}
			}
		}
		servers = append(servers, s)
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("select at least one DNS server")
	}
	return servers, nil
}

type queryResult struct {
	server string
	probe  probe
	err    error
}

type lookupFunc func(context.Context, string, string) (probe, error)

func verifiedLookup(ctx context.Context, server, domain string) (probe, error) {
	qCtx, cancel := context.WithTimeout(ctx, dnsQueryTimeout)
	defer cancel()
	ips, err := resolveAll(qCtx, server, domain)
	if err != nil {
		return probe{}, err
	}
	ips = slices.DeleteFunc(ips, func(ip string) bool {
		a, err := netip.ParseAddr(ip)
		return err != nil || !a.IsGlobalUnicast() || a.IsPrivate()
	})
	if len(ips) == 0 {
		return probe{}, fmt.Errorf("no public A record")
	}
	return probeBest(ctx, domain, ips)
}

// Check every server independently. A successful fallback must never improve a failed server's score.
func compare(ctx context.Context, servers, domains []string, lookup lookupFunc) ([]queryResult, []ServerScore) {
	rows := make([][]queryResult, len(servers))
	type job struct{ server, domain int }
	jobs := make(chan job)
	var wg sync.WaitGroup
	for i := range rows {
		rows[i] = make([]queryResult, len(domains))
	}
	for range min(12, len(servers)*3, len(domains)*len(servers)) {
		wg.Go(func() {
			for j := range jobs {
				server := servers[j.server]
				res := queryResult{server: server, err: ctx.Err()}
				if res.err == nil {
					res.probe, res.err = lookup(ctx, server, strings.TrimSpace(domains[j.domain]))
				}
				rows[j.server][j.domain] = res
			}
		})
	}
	for d := range domains {
		for s := range servers {
			jobs <- job{s, d}
		}
	}
	close(jobs)
	wg.Wait()
	return rank(rows, servers, domains)
}

// Prefer broad coverage, then low average handshake time. Fill gaps from the next provider.
func rank(rows [][]queryResult, servers, domains []string) ([]queryResult, []ServerScore) {
	scores := make([]ServerScore, len(servers))
	order := make([]int, len(servers))
	for i, server := range servers {
		order[i] = i
		score := ServerScore{Server: server, Total: len(domains)}
		var total time.Duration
		for _, r := range rows[i] {
			if r.err == nil && r.probe.IP != "" {
				score.Verified++
				total += r.probe.Latency
			}
		}
		if score.Verified > 0 {
			score.LatencyMs = (total / time.Duration(score.Verified)).Milliseconds()
		}
		scores[i] = score
	}
	slices.SortStableFunc(order, func(i, j int) int {
		if scores[i].Verified != scores[j].Verified {
			return scores[j].Verified - scores[i].Verified
		}
		return int(scores[i].LatencyMs - scores[j].LatencyMs)
	})
	results := make([]queryResult, len(domains))
	for d := range domains {
		results[d].err = fmt.Errorf("no verified IP for %s", domains[d])
		for _, i := range order {
			r := rows[i][d]
			if r.err == nil && r.probe.IP != "" {
				results[d] = r
				scores[i].Selected++
				break
			}
			if len(order) == 1 && r.err != nil {
				results[d] = r
			}
		}
	}
	sorted := make([]ServerScore, len(order))
	for i, k := range order {
		sorted[i] = scores[k]
	}
	return results, sorted
}

var previewSlot = make(chan struct{}, 1)

// Compare tests the saved domain list without changing the schedule or the hosts file.
func Compare(ctx context.Context, values []string) ([]ServerScore, error) {
	servers, err := normalizeServers(values)
	if err != nil {
		return nil, err
	}
	select {
	case previewSlot <- struct{}{}:
		defer func() { <-previewSlot }()
	default:
		return nil, fmt.Errorf("DNS test already running")
	}
	testCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	// Preserve partial coverage on the internal deadline, but honor client cancellation.
	_, scores := compare(testCtx, servers, GetSettings().Domains, verifiedLookup)
	return scores, ctx.Err()
}
