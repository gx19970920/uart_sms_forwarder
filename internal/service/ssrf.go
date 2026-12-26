package service

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// validateExternalURL enforces http/https and blocks loopback, private,
// link-local (including cloud metadata 169.254.169.254), multicast, and
// unspecified destinations to prevent SSRF from webhook/proxy configurations.
func validateExternalURL(rawURL string, allowedSchemes ...string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("无效的目标 URL")
	}

	if len(allowedSchemes) == 0 {
		allowedSchemes = []string{"http", "https"}
	}
	schemeOK := false
	for _, s := range allowedSchemes {
		if strings.EqualFold(parsed.Scheme, s) {
			schemeOK = true
			break
		}
	}
	if !schemeOK {
		return nil, fmt.Errorf("不允许的 URL 协议: %s", parsed.Scheme)
	}

	host := parsed.Hostname()
	if host == "" {
		return nil, fmt.Errorf("URL 缺少主机名")
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return nil, fmt.Errorf("禁止访问本地回环地址")
	}

	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return nil, fmt.Errorf("禁止访问内网或受限 IP 地址")
		}
		return parsed, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("解析目标主机失败: %w", err)
	}
	for _, addr := range addrs {
		if isBlockedIP(addr.IP) {
			return nil, fmt.Errorf("禁止访问内网或受限 IP 地址")
		}
	}
	return parsed, nil
}

func isBlockedIP(ip net.IP) bool {
	return ip == nil ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func newSafeHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("重定向次数过多")
			}
			if _, err := validateExternalURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}
