// Package httpclient builds clients that never inherit environment proxies.
package httpclient

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func Transport(proxy *url.URL) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	return transport
}

func Direct(timeout time.Duration) *http.Client {
	return &http.Client{Transport: Transport(nil), Timeout: timeout}
}

func New(proxy string, timeout time.Duration) (*http.Client, error) {
	u, err := ParseProxy(proxy)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: Transport(u), Timeout: timeout}, nil
}

func ParseProxy(proxy string) (*url.URL, error) {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" {
		return nil, nil
	}
	u, err := url.Parse(proxy)
	if err != nil || u.Scheme == "" || u.Host == "" {
		// Never include proxy credentials, query parameters or fragments in diagnostics.
		if strings.ContainsAny(proxy, "@?#") {
			return nil, errors.New("invalid proxy URL")
		}
		return nil, fmt.Errorf("invalid proxy URL %q", proxy)
	}
	return u, nil
}
