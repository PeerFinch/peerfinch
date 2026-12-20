package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestLocalSignalingNoProxyOrRedirect(t *testing.T) {
	client := signalingClient(t.Context(), true)
	if client.Transport != nil || client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("unexpected client scope")
	}
}
func TestMacLoopbackProxyScope(t *testing.T) {
	raw := "HTTPSEnable : 1\nHTTPSProxy : 127.0.0.1\nHTTPSPort : 19080\n"
	if v := macLoopbackProxy(raw, nil); v != "http://127.0.0.1:19080" {
		t.Fatal(v)
	}
	if v := macLoopbackProxy(strings.Replace(raw, "127.0.0.1", "::1", 1), nil); v != "http://[::1]:19080" {
		t.Fatal(v)
	}
	for _, key := range []string{"https_proxy=", "HTTP_PROXY=custom", "ALL_PROXY=other", "no_proxy=example.org"} {
		if macLoopbackProxy(raw, []string{key}) != "" {
			t.Fatal("overrode user proxy")
		}
	}
	for _, test := range []string{
		strings.Replace(raw, "Enable : 1", "Enable : 0", 1),
		strings.Replace(raw, "127.0.0.1", "test.example", 1),
		strings.Replace(raw, "127.0.0.1", "localhost@example.org", 1),
		strings.Replace(raw, "19080", "65536", 1),
		strings.Replace(raw, "19080", "0", 1),
		strings.Replace(raw, "19080", "8080/abc", 1),
		"SOCKSEnable : 1",
	} {
		if macLoopbackProxy(test, nil) != "" {
			t.Fatal("unexpected proxy adopted")
		}
	}
}
