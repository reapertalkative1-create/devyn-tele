package proxycheck

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// GeoInfo describes where a proxy host appears to be located and how good the
// connection to Telegram was.
type GeoInfo struct {
	CountryCode string `json:"countryCode"`
	Country     string `json:"country"`
	City        string `json:"city,omitempty"`
	ISP         string `json:"isp,omitempty"`
	Flag        string `json:"flag,omitempty"`
}

// GeoClient resolves an IP address to approximate location data using a public
// IP geolocation service. A missing internet connection or a rate limit simply
// yields nil, never an error surfaced to the user.
type GeoClient struct {
	BatchEndpoint string
	HTTP          *http.Client

	mu      sync.Mutex
	cache   map[string]*GeoInfo
	backoff time.Time
}

// NewGeoClient builds a geo client with a short timeout so lookups cannot stall
// a proxy check. Results are cached per IP and the client pauses after a rate
// limit, so checking thousands of proxies stays fast and polite.
//
// Lookups go through the provider's batch endpoint (100 IPs per request) rather
// than one request per proxy: checking a list concurrently otherwise trips the
// per-minute limit immediately and leaves most proxies without a country.
func NewGeoClient() *GeoClient {
	return &GeoClient{
		BatchEndpoint: "http://ip-api.com/batch?fields=status,country,countryCode,city,isp,query",
		HTTP:          &http.Client{Timeout: 10 * time.Second},
		cache:         make(map[string]*GeoInfo, 512),
	}
}

// LookupMany resolves many hosts at once and returns a map keyed by the host
// exactly as it was passed in. Cached and private hosts never leave the process.
// Missing entries simply mean "unknown location" for that host.
func (g *GeoClient) LookupMany(ctx context.Context, hosts []string) map[string]*GeoInfo {
	out := make(map[string]*GeoInfo, len(hosts))
	if g == nil || len(hosts) == 0 {
		return out
	}

	pending := make(map[string]string, len(hosts))
	g.mu.Lock()
	if g.cache == nil {
		g.cache = make(map[string]*GeoInfo, 64)
	}
	g.mu.Unlock()
	for _, host := range hosts {
		if host == "" {
			continue
		}
		if _, ok := out[host]; ok {
			continue
		}
		ip := g.resolveIP(ctx, host)
		if ip == nil {
			continue
		}
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() {
			out[host] = &GeoInfo{CountryCode: "LO", Country: "Nội bộ", Flag: "🏠"}
			continue
		}
		key := ip.String()
		g.mu.Lock()
		cached, ok := g.cache[key]
		g.mu.Unlock()
		if ok {
			out[host] = cached
			continue
		}
		pending[host] = key
	}
	if len(pending) == 0 {
		return out
	}

	queries := make([]string, 0, len(pending))
	owners := make(map[string][]string, len(pending))
	for host, key := range pending {
		if _, seen := owners[key]; !seen {
			queries = append(queries, key)
		}
		owners[key] = append(owners[key], host)
	}

	const chunkSize = 100
	for start := 0; start < len(queries); start += chunkSize {
		end := start + chunkSize
		if end > len(queries) {
			end = len(queries)
		}
		resolved := g.lookupChunk(ctx, queries[start:end])
		for key, info := range resolved {
			g.mu.Lock()
			g.cache[key] = info
			g.mu.Unlock()
			for _, host := range owners[key] {
				out[host] = info
			}
		}
	}
	return out
}

func (g *GeoClient) resolveIP(ctx context.Context, host string) net.IP {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip != nil {
		return ip
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return nil
	}
	return ips[0]
}

// lookupChunk posts up to 100 IPs and returns the resolved entries. A rate
// limit sets a short backoff and retries once, so one burst does not discard
// the whole list's location data.
func (g *GeoClient) lookupChunk(ctx context.Context, ips []string) map[string]*GeoInfo {
	type query struct {
		Query string `json:"query"`
	}
	body := make([]query, len(ips))
	for i, ip := range ips {
		body[i] = query{Query: ip}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil
	}

	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				return nil
			}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, g.BatchEndpoint, bytes.NewReader(payload))
		if err != nil {
			return nil
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("User-Agent", "devyn-proxycheck/1.0")

		response, err := g.HTTP.Do(request)
		if err != nil {
			return nil
		}
		if response.StatusCode == http.StatusTooManyRequests {
			response.Body.Close()
			g.mu.Lock()
			g.backoff = time.Now().Add(5 * time.Second)
			g.mu.Unlock()
			continue
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			return nil
		}

		var rows []struct {
			Status      string `json:"status"`
			Country     string `json:"country"`
			CountryCode string `json:"countryCode"`
			City        string `json:"city"`
			ISP         string `json:"isp"`
			Query       string `json:"query"`
		}
		err = json.NewDecoder(response.Body).Decode(&rows)
		response.Body.Close()
		if err != nil {
			return nil
		}

		resolved := make(map[string]*GeoInfo, len(rows))
		for _, row := range rows {
			if row.Status != "success" || row.CountryCode == "" || row.Query == "" {
				continue
			}
			resolved[row.Query] = &GeoInfo{
				CountryCode: row.CountryCode,
				Country:     row.Country,
				City:        row.City,
				ISP:         row.ISP,
				Flag:        flagEmoji(row.CountryCode),
			}
		}
		return resolved
	}
	return nil
}

// Lookup resolves a single host. It shares the cache with LookupMany so a bulk
// check and a single check never duplicate provider requests.
func (g *GeoClient) Lookup(ctx context.Context, host string) *GeoInfo {
	if g == nil {
		return nil
	}
	found := g.LookupMany(ctx, []string{host})
	return found[host]
}

// flagEmoji turns "VN" into 🇻🇳 using regional indicator symbols.
func flagEmoji(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 2 {
		return ""
	}
	runes := make([]rune, 0, 2)
	for _, char := range code {
		if char < 'A' || char > 'Z' {
			return ""
		}
		runes = append(runes, 0x1F1E6+(char-'A'))
	}
	return string(runes)
}

// Strength rates a check result for display: how usable the route to Telegram is.
func Strength(result Result) string {
	if !result.OK {
		return "dead"
	}
	switch {
	case result.LatencyMs <= 400:
		return "strong"
	case result.LatencyMs <= 900:
		return "medium"
	default:
		return "weak"
	}
}
