package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestICEWaitBounds(t *testing.T) {
	for _, tc := range []struct {
		name, mode                       string
		relay, complete, cancel, elapsed time.Duration
		fail                             bool
	}{
		{"all finished", "auto", 0, time.Millisecond, 0, time.Millisecond, false},
		{"healthy relay with unavailable alternatives", "relay", time.Second, 0, 0, time.Second + relayGrace, false},
		{"short window for alternatives", "auto", time.Second, time.Second * 3, 0, time.Second + relayGrace, false},
		{"all alternatives ready", "auto", time.Second, time.Millisecond * 1500, 0, 1500 * time.Millisecond, false},
		{"direct fallback", "auto", 0, 0, 0, autoGatherLimit, false},
		{"no silent downgrade", "relay", 0, 0, 0, relayGatherLimit, true},
		{"canceled while waiting", "relay", 0, 0, time.Second, time.Second, true},
		{"canceled after relay", "auto", time.Second, 0, 1300 * time.Millisecond, 1300 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				finished := make(chan struct{})
				g := &iceGather{tc.mode, make(chan struct{}, 1)}
				g.candidate(nil)
				for _, ty := range []webrtc.ICECandidateType{webrtc.ICECandidateTypeHost, webrtc.ICECandidateTypeSrflx, webrtc.ICECandidateTypePrflx} {
					g.candidate(&webrtc.ICECandidate{Typ: ty})
				}
				if tc.complete > 0 {
					time.AfterFunc(tc.complete, func() { close(finished) })
				}
				if tc.cancel > 0 {
					time.AfterFunc(tc.cancel, cancel)
				}
				if tc.relay > 0 {
					time.AfterFunc(tc.relay, func() {
						for range 4 {
							g.candidate(&webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeRelay})
						}
					})
				}
				start := time.Now()
				err := g.wait(ctx, finished)
				if elapsed := time.Since(start); elapsed != tc.elapsed || (err != nil) != tc.fail {
					t.Fatalf("elapsed %s, err %v", elapsed, err)
				}
				if tc.cancel > 0 && !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			})
		})
	}
}
func TestICEStandardGatherForDirectAndLocal(t *testing.T) {
	turn := []webrtc.ICEServer{{URLs: []string{"turn:turn.cloudflare.com:3478?transport=udp"}}}
	stun := []webrtc.ICEServer{{URLs: []string{"stun:stun.cloudflare.com:3478"}}}
	for _, r := range []routeConfig{{mode: "direct"}, {local: true, mode: "relay"}, {local: true, mode: "auto"}} {
		if newICEGather(nil, r, turn) != nil {
			t.Fatal("unexpected early cutoff")
		}
	}
	if newICEGather(nil, routeConfig{mode: "auto"}, stun) != nil {
		t.Fatal("waiting for absent relay")
	}
	complete := make(chan struct{})
	close(complete)
	var normal *iceGather
	must(t, normal.wait(t.Context(), complete))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(normal.wait(ctx, nil), context.Canceled) {
		t.Fatal("canceled gathering")
	}
}

func TestPreferredServersKeepCredentialsAndAlternatives(t *testing.T) {
	stun := "stun:stun.cloudflare.com:3478"
	udp := "turn:turn.cloudflare.com:3478?transport=udp"
	tls := "turns:turn.cloudflare.com:443?transport=tcp"
	alternate := "turn:turn.cloudflare.com:80?transport=tcp"
	configured := []webrtc.ICEServer{
		{URLs: []string{stun, "stun:stun.cloudflare.com:443"}},
		{URLs: []string{alternate, udp, tls}, Username: "ephemeral", Credential: "short"},
	}
	want := []webrtc.ICEServer{
		{URLs: []string{stun}},
		{URLs: []string{udp, tls}, Username: "ephemeral", Credential: "short"},
	}
	if !reflect.DeepEqual(preferredServers(configured), want) {
		t.Fatal("bad first attempt")
	}
	if len(configured[1].URLs) != 3 || configured[1].URLs[0] != alternate {
		t.Fatal("mutated retry list")
	}
	for _, list := range [][]webrtc.ICEServer{
		configured[:1],
		{{URLs: []string{alternate}, Username: "temp", Credential: "one"}},
	} {
		if !reflect.DeepEqual(preferredServers(list), list) {
			t.Fatal("dropped only available address")
		}
	}
}

func TestRelayRejectsMissingServerAndUnexpectedBackup(t *testing.T) {
	a, b := friends(t)
	c, err := a.get(b.self.Name)
	must(t, err)
	for _, list := range [][]webrtc.ICEServer{
		nil,
		{{URLs: []string{"stun:stun.cloudflare.com:3478"}}},
		{{URLs: []string{"turn:turn.cloudflare.com:3478?transport=udp", "turn:other.invalid:80"}, Username: "temp", Credential: "one"}},
	} {
		if e, err := newEndpoint(t.Context(), a, c, routeConfig{mode: "relay"}, list); err == nil {
			e.close()
			t.Fatal("unexpected relay policy")
		}
	}
}

func TestLinuxCandidateInterfaceScope(t *testing.T) {
	for _, name := range []string{"br-6af082a6ba54", "docker0", "vethfef01f9"} {
		if usableInterface(name) {
			t.Fatal("expected container device to be skipped", name)
		}
	}
	for _, name := range []string{"eth0", "wlan0", "wg0", "tun0", "tailscale0", "br-home", "br0", "veth-custom", "docker-lan"} {
		if !usableInterface(name) {
			t.Fatal("unexpected interface exclusion", name)
		}
	}
}
