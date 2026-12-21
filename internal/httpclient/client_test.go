package httpclient

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestClientUsesOnlyExplicitProxy(t *testing.T) {
	direct, err := New("", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	directTransport := direct.Transport.(*http.Transport)
	if directTransport.Proxy != nil {
		t.Fatal("direct client inherited a proxy function")
	}

	proxied, err := New("http://127.0.0.1:4090", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	proxyURL, err := proxied.Transport.(*http.Transport).Proxy(req)
	if err != nil {
		t.Fatal(err)
	}
	if got := proxyURL.String(); got != "http://127.0.0.1:4090" {
		t.Fatalf("proxy URL = %q", got)
	}

	for _, invalid := range []string{"not-a-url", "://broken"} {
		if _, err := New(invalid, time.Second); err == nil {
			t.Errorf("New(%q) unexpectedly succeeded", invalid)
		}
	}
}

func TestInvalidProxyOmitsCredentials(t *testing.T) {
	_, err := New("http://user:secret@%zz", time.Second)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("invalid proxy error = %v", err)
	}
}
