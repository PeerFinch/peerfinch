package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// macOS GUI apps and SSH sessions can use the same enabled loopback HTTPS
// proxy. Explicit proxy settings (including exclusions) take precedence.
func macLoopbackProxy(settings string, env []string) string {
	for _, setting := range env {
		key, _, _ := strings.Cut(setting, "=")
		switch strings.ToUpper(key) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
			return ""
		}
	}
	values := make(map[string]string)
	for _, line := range strings.Split(settings, "\n") {
		parts := strings.Fields(line)
		if len(parts) == 3 && parts[1] == ":" {
			values[parts[0]] = parts[2]
		}
	}
	host := values["HTTPSProxy"]
	port, err := strconv.Atoi(values["HTTPSPort"])
	if values["HTTPSEnable"] != "1" || (host != "127.0.0.1" && host != "localhost" && host != "::1") || err != nil || port < 1 || port > 65535 {
		return ""
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func systemHTTPSProxy(ctx context.Context, env []string) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	settings, err := exec.CommandContext(check, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return ""
	}
	return macLoopbackProxy(string(settings), env)
}

// Use a private transport for remote signaling. Leave process settings,
// localhost, and WebRTC data connections untouched.
func signalingClient(ctx context.Context, local bool) *http.Client {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if !local {
		if proxy := systemHTTPSProxy(ctx, os.Environ()); proxy != "" {
			if transport, ok := http.DefaultTransport.(*http.Transport); ok {
				if address, err := url.Parse(proxy); err == nil {
					t := transport.Clone()
					t.Proxy = http.ProxyURL(address)
					client.Transport = t
				}
			}
		}
	}
	return client
}
