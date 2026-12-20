package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"
)

// One signed description travels in each direction. A single unreachable
// TURN address can otherwise exhaust both peers' shared signaling deadline.
// Collect alternatives briefly after a usable relay is available.
const (
	relayGrace       = 900 * time.Millisecond
	autoGatherLimit  = 7 * time.Second
	relayGatherLimit = 13 * time.Second
)

type iceGather struct {
	mode  string
	relay chan struct{}
}

// Avoid advertising Linux container bridges to every contact. Keep physical
// NICs, VPNs and user-managed bridges with other names.
var containerInterface = regexp.MustCompile(`^(docker[0-9]+|br-[a-f0-9]{12}|veth[a-f0-9]{6,})$`)

func usableInterface(name string) bool { return !containerInterface.MatchString(name) }

func hasRelay(servers []webrtc.ICEServer) bool {
	for _, s := range servers {
		for _, u := range s.URLs {
			if strings.HasPrefix(u, "turn:") || strings.HasPrefix(u, "turns:") {
				return true
			}
		}
	}
	return false
}

// Native peers use one offer and answer. A small first set keeps the number
// of candidate pairs manageable. Only select URLs the trusted server sent.
func preferredServers(servers []webrtc.ICEServer) []webrtc.ICEServer {
	var first []webrtc.ICEServer
	for _, s := range servers {
		var urls []string
		for _, u := range s.URLs {
			switch u {
			case "stun:stun.cloudflare.com:3478",
				"turn:turn.cloudflare.com:3478?transport=udp",
				"turns:turn.cloudflare.com:443?transport=tcp":
				urls = append(urls, u)
			}
		}
		if len(urls) > 0 {
			s.URLs = urls
			first = append(first, s)
		}
	}
	if !hasRelay(first) {
		return servers
	}
	return first
}

func newICEGather(pc *webrtc.PeerConnection, r routeConfig, servers []webrtc.ICEServer) *iceGather {
	if r.local || r.mode == "direct" || r.testPair != nil || !hasRelay(servers) {
		return nil
	}
	g := &iceGather{r.mode, make(chan struct{}, 1)}
	pc.OnICECandidate(g.candidate)
	return g
}

func (g *iceGather) candidate(c *webrtc.ICECandidate) {
	if c != nil && c.Typ == webrtc.ICECandidateTypeRelay {
		select {
		case g.relay <- struct{}{}:
		default:
		}
	}
}

func (g *iceGather) wait(ctx context.Context, complete <-chan struct{}) error {
	if g == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-complete:
			return nil
		}
	}
	limit := autoGatherLimit
	if g.mode == "relay" {
		limit = relayGatherLimit
	}
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-complete:
		return nil
	case <-timeout.C:
		if g.mode == "relay" {
			return errors.New("TURN gathering timeout")
		}
		return nil
	case <-g.relay:
		grace := time.NewTimer(relayGrace)
		defer grace.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-complete:
			return nil
		case <-grace.C:
			return nil
		}
	}
}
