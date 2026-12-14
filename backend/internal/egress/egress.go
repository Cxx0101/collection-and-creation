package egress

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

var blockedNetworks = func() []*net.IPNet {
	cidrs := []string{
		"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001:db8::/32", "fc00::/7", "fec0::/10", "ff00::/8",
	}
	networks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, _ := net.ParseCIDR(cidr)
		networks = append(networks, network)
	}
	return networks
}()

func production() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))) {
	case "production", "prod", "release":
		return true
	default:
		return false
	}
}

func ValidateURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return errors.New("请填写有效的 HTTPS 地址")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("地址仅支持 HTTP 或 HTTPS")
	}
	if production() && parsed.Scheme != "https" {
		return errors.New("生产环境要求使用 HTTPS 地址")
	}
	host := strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
	if host == "" {
		return errors.New("请填写有效的地址")
	}
	if !production() {
		return nil
	}
	if blockedHostname(host) {
		return errors.New("不允许使用内网或回环地址")
	}
	if ip := net.ParseIP(host); ip != nil {
		if BlockedIP(ip) {
			return errors.New("不允许使用内网或保留地址")
		}
		return nil
	}
	return nil
}

func ValidateBaseURL(raw string) error {
	if err := ValidateURL(raw); err != nil {
		return err
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("请填写有效的地址")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("服务地址不能包含查询参数或锚点")
	}
	return nil
}

func ValidateProxyURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return errors.New("请填写有效的代理地址")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("代理地址仅支持 HTTP 或 HTTPS")
	}
	if production() && parsed.Scheme != "https" {
		return errors.New("生产环境代理要求使用 HTTPS 地址")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("代理地址不能包含查询参数或锚点")
	}
	host := strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
	if host == "" {
		return errors.New("请填写有效的代理地址")
	}
	if production() {
		if blockedHostname(host) {
			return errors.New("生产环境不允许使用内网或回环代理")
		}
		if ip := net.ParseIP(host); ip != nil && BlockedIP(ip) {
			return errors.New("生产环境不允许使用内网或保留代理地址")
		}
	}
	return nil
}

func blockedHostname(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	return host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa")
}

func BlockedIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, network := range blockedNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

var developmentTransport = newTransport(false)
var productionTransport = newTransport(true)

func newTransport(protected bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	proxy := http.ProxyFromEnvironment
	if protected {
		proxy = nil
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || BlockedIP(ip) {
				return fmt.Errorf("拒绝连接内网或保留地址 %s", host)
			}
			return nil
		}
	}
	return &http.Transport{
		Proxy:               proxy,
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

var (
	proxyTransportMu    sync.Mutex
	proxyTransportCache = map[string]*http.Transport{}
)

func cachedProxyTransport(proxy *url.URL, protected bool) *http.Transport {
	key := fmt.Sprintf("%t|%s", protected, proxy.String())
	proxyTransportMu.Lock()
	defer proxyTransportMu.Unlock()
	if existing, ok := proxyTransportCache[key]; ok {
		return existing
	}
	if len(proxyTransportCache) >= 32 {
		for oldKey, oldTransport := range proxyTransportCache {
			oldTransport.CloseIdleConnections()
			delete(proxyTransportCache, oldKey)
			break
		}
	}
	transport := newTransport(protected)
	transport.Proxy = http.ProxyURL(proxy)
	proxyTransportCache[key] = transport
	return transport
}

type restrictedTransport struct {
	http.RoundTripper
}

func (transport restrictedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := ValidateURL(req.URL.String()); err != nil {
		return nil, err
	}
	return transport.RoundTripper.RoundTrip(req)
}

func Client(timeout time.Duration) *http.Client {
	client := MediaClient(timeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func ClientWithProxy(timeout time.Duration, proxyURL string) (*http.Client, error) {
	if strings.TrimSpace(proxyURL) == "" {
		return Client(timeout), nil
	}
	if err := ValidateProxyURL(proxyURL); err != nil {
		return nil, err
	}
	proxy, err := url.Parse(strings.TrimSpace(proxyURL))
	if err != nil {
		return nil, errors.New("请填写有效的代理地址")
	}
	protected := production()
	transport := cachedProxyTransport(proxy, protected)
	var roundTripper http.RoundTripper = transport
	if protected {
		roundTripper = restrictedTransport{transport}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: roundTripper,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

func RoundTripper() http.RoundTripper {
	if production() {
		return restrictedTransport{productionTransport}
	}
	return developmentTransport
}

func MediaClient(timeout time.Duration) *http.Client {
	var transport http.RoundTripper = developmentTransport
	if production() {
		transport = restrictedTransport{productionTransport}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			if production() && req.URL.Scheme != "https" {
				return errors.New("拒绝跳转到非 HTTPS 地址")
			}
			if production() {
				host := strings.Trim(req.URL.Hostname(), "[]")
				ip := net.ParseIP(host)
				if blockedHostname(host) || (ip != nil && BlockedIP(ip)) {
					return errors.New("拒绝跳转到内网或保留地址")
				}
			}
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			return nil
		},
	}
}
