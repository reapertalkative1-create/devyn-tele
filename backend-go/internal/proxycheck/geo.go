package proxycheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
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
	Endpoint string
	HTTP     *http.Client
}

// NewGeoClient builds a geo client with a short timeout so lookups cannot stall
// a proxy check.
func NewGeoClient() *GeoClient {
	return &GeoClient{
		Endpoint: "http://ip-api.com/json/%s?fields=status,country,countryCode,city,isp",
		HTTP:     &http.Client{Timeout: 4 * time.Second},
	}
}

// Lookup resolves the host to a GeoInfo. Hostnames are resolved to an IP first;
// private or loopback addresses are skipped because they carry no location.
func (g *GeoClient) Lookup(ctx context.Context, host string) *GeoInfo {
	if g == nil {
		return nil
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
		if err != nil || len(ips) == 0 {
			return nil
		}
		ip = ips[0]
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() {
		return &GeoInfo{CountryCode: "LO", Country: "Nội bộ", Flag: "🏠"}
	}

	endpoint := fmt.Sprintf(g.Endpoint, ip.String())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	request.Header.Set("User-Agent", "devyn-proxycheck/1.0")

	response, err := g.HTTP.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil
	}

	var payload struct {
		Status      string `json:"status"`
		Country     string `json:"country"`
		CountryCode string `json:"countryCode"`
		City        string `json:"city"`
		ISP         string `json:"isp"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil
	}
	if payload.Status != "success" || payload.CountryCode == "" {
		return nil
	}
	return &GeoInfo{
		CountryCode: payload.CountryCode,
		Country:     payload.Country,
		City:        payload.City,
		ISP:         payload.ISP,
		Flag:        flagEmoji(payload.CountryCode),
	}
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
