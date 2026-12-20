package main

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func labAdapter(t *testing.T) adapter {
	t.Helper()
	ip, n, err := net.ParseCIDR("127.0.0.1/8")
	must(t, err)
	return adapter{"loopback", ip, n}
}
func TestPairInvitationAndNetworkBoundaries(t *testing.T) {
	a := labAdapter(t)
	ln, inv, err := pairListener(a)
	must(t, err)
	defer ln.Close()
	if _, err = parsePairInvite(inv.encode()); err == nil {
		t.Fatal("public menu accepted loopback")
	}
	inv.Host = "192.168.42.7"
	raw := inv.encode()
	if len(raw) > 2048 {
		t.Fatal("too large")
	}
	_, err = parsePairInvite(raw)
	must(t, err)
	for _, ip := range []string{"8.8.8.8", "0.0.0.0", "example.org", "::1", "::ffff:10.3.2.1", "127.0.0.1", "169.254.1.1"} {
		alt := inv
		alt.Host = ip
		if _, err := parsePairInvite(alt.encode()); err == nil {
			t.Fatalf("accepted %s", ip)
		}
	}
	for _, bad := range []string{"wrong", raw + "1", raw + "=", strings.Repeat("x", 5000)} {
		if _, err := parsePairInvite(bad); err == nil {
			t.Fatal("accepted malformed code")
		}
	}
	inv.DER[0] ^= 1
	if _, err = parsePairInvite(inv.encode()); err == nil {
		t.Fatal("accepted corrupt TLS certificate")
	}
	if (pairIPs{net.ParseIP("192.168.1.10"), a.ip}).valid() {
		t.Fatal("mixed loopback and private network")
	}
	if (pairIPs{net.ParseIP("192.168.1.1"), net.ParseIP("1.2.3.4")}).valid() {
		t.Fatal("public IP")
	}
	if !(pairIPs{net.ParseIP("10.1.1.1"), net.ParseIP("10.1.1.2")}).valid() {
		t.Fatal("private peers rejected")
	}
}
func TestPairDirectRoundTrip(t *testing.T) {
	for _, tc := range []string{"ok", "wrong-ticket", "wrong-certificate"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			a := labAdapter(t)
			ln, inv, err := pairListener(a)
			must(t, err)
			defer ln.Close()
			token := inv.Token
			var first, second bytes.Buffer
			result := make(chan error, 1)
			go func() {
				c, err := ln.Accept()
				if err == nil {
					err = pairRun(ctx, c, true, token, &first)
				}
				result <- err
			}()
			if tc == "wrong-ticket" {
				inv.Token = randomID()
			}
			if tc == "wrong-certificate" {
				other, bad, e := pairListener(a)
				must(t, e)
				other.Close()
				inv.DER = bad.DER
			}
			c, err := pairJoin(ctx, inv, a)
			if err == nil {
				err = pairRun(ctx, c, false, inv.Token, &second)
			}
			var server error
			select {
			case server = <-result:
			case <-time.After(12 * time.Second):
				t.Fatal("server stuck")
			}
			if tc == "ok" {
				must(t, err)
				must(t, server)
			} else if err == nil || server == nil {
				t.Fatal("accepted invalid setup")
			}
			for _, log := range []string{first.String(), second.String()} {
				if strings.Contains(log, "PASS") != (tc == "ok") {
					t.Fatalf("incorrect completion status %s", log)
				}
				if strings.Contains(log, inv.Token) || strings.Contains(log, "127.0.0.1") {
					t.Fatal("sensitive summary")
				}
			}
		})
	}
}
func TestPairMenuRejectsInvalidInput(t *testing.T) {
	for _, in := range []string{"", "0\n", "2\nnot-an-invite\n"} {
		if pairMenu(t.Context(), strings.NewReader(in), new(bytes.Buffer)) == nil {
			t.Fatal("accepted invalid input")
		}
	}
	a := labAdapter(t)
	for _, in := range []string{"0", "-1", "3", "bad"} {
		if _, err := chooseAdapter(bufio.NewScanner(strings.NewReader(in)), new(bytes.Buffer), []adapter{a, a}); err == nil {
			t.Fatal("invalid interface choice")
		}
	}
	var output bytes.Buffer
	must(t, pairMenu(t.Context(), strings.NewReader("3\n"), &output))
	if !strings.Contains(output.String(), "PASS") {
		t.Fatal("missing local result")
	}
}
