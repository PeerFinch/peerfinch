package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Readiness describes the ordinary receivers only. No mail, aliases, project
// data or raw version markers belong in a check before either host reads a file.
type checkReadiness struct {
	State          string `json:"state"`
	Receiver       string `json:"receiver"`
	PeerReceiver   string `json:"peer_receiver"`
	ReceiverNotice string `json:"receiver_notice"`
}

var (
	errCheckReadyUsage = errors.New("use check @PEER ready or check MEET_CODE ready with an existing local pair and no other arguments")
	errCheckOffline    = errors.New("both ordinary receivers are stopped. Keep both identities. Ask in each chat before starting its receiver. Other permitted mail may sync")
	errCheckSelfOff    = errors.New("this chat's ordinary receiver is stopped. Keep this identity. Ask before starting its receiver. Other permitted mail may sync")
	errCheckPeerOff    = errors.New("the other chat's ordinary receiver is stopped. Keep its identity. Ask there before starting its receiver. Other permitted mail may sync")
	errCheckUpgrade    = errors.New("a running receiver is older than this client. Check which chat has the older receiver and ask there before updating it")
	errCheckUnknown    = errors.New("cannot verify a compatible receiver. Keep the original identities and receivers unchanged. Check each chat's status and client version")
)

// reviewVersion already screens the marker and the protocol. Only a canonical
// earlier release warrants an upgrade suggestion. A newer one needs inspection.
func olderCheckRelease(release string) bool {
	got, want := strings.Split(release, "."), strings.Split(version, ".")
	if len(got) != 3 || len(want) != 3 {
		return false
	}
	order := 0
	for i, part := range got {
		a, err := strconv.ParseUint(part, 10, 32)
		b, e := strconv.ParseUint(want[i], 10, 32)
		if err != nil || e != nil || strconv.FormatUint(a, 10) != part {
			return false
		}
		if order == 0 {
			order = cmp.Compare(a, b)
		}
	}
	return order < 0
}

func checkReceiver(p *Profile) string {
	active := reviewRunning(p)
	if active == nil {
		return "unknown"
	}
	if !*active {
		return "stopped"
	}
	release := reviewVersion(p)
	if active = reviewRunning(p); active == nil || !*active {
		return "unknown"
	}
	if release == version {
		return "ready"
	}
	if olderCheckRelease(release) {
		return "update_required"
	}
	return "unknown"
}

func (p *Profile) checkGrants(pair checkPair) [2]string {
	a, err := p.members()
	if err != nil || checkMemberPath(p.path) != nil {
		return [2]string{}
	}
	return p.followReviewPolicies(a, chatOwner{Name: pair.peer, Pin: pair.pin})
}

// Sending can hold the owner and outbox locks. Never wait for startup there.
func (p *Profile) checkReceivers(pair checkPair) (checkReadiness, error) {
	return p.probeCheckReceivers(context.Background(), pair, 0)
}

// Foreground connect owns its endpoint lock before it publishes the version.
// Only the read-only ready command waits for a missing marker. Its two probes
// share one deadline. An existing marker, even a bad one, needs no wait.
func waitCheckMarker(ctx context.Context, p *Profile, until time.Time) error {
	path := filepath.Join(p.path, connectorFile)
	for p.running() {
		_, err := os.Lstat(path)
		left := time.Until(until)
		if !os.IsNotExist(err) || left <= 0 {
			break
		}
		select {
		case <-ctx.Done():
			return errWriteCanceled
		case <-time.After(min(left, 25*time.Millisecond)):
		}
	}
	return nil
}

// Confirm local membership, keys and both grants before probing the peer and
// again before returning. A changed approval requirement invalidates this read.
func (p *Profile) probeCheckReceivers(ctx context.Context, pair checkPair, grace time.Duration) (checkReadiness, error) {
	grants := p.checkGrants(pair)
	if grants[0] == "" {
		return checkReadiness{}, errCheckPair
	}
	other := &Profile{path: memberPath(p.owner, pair.peer)}
	if grace > 0 {
		until := time.Now().Add(grace)
		for _, q := range []*Profile{p, other} {
			if err := waitCheckMarker(ctx, q, until); err != nil {
				return checkReadiness{}, err
			}
		}
	}
	// A lock or marker observed before the wait is never proof of readiness.
	self := checkReceiver(p)
	peer := checkReceiver(other)
	if p.checkGrants(pair) != grants {
		return checkReadiness{}, errCheckPair
	}
	return checkReadiness{Receiver: self, PeerReceiver: peer}, nil
}

// A stopped recipient can still receive an already queued check later.
// The summary warns about the wait even when the sender could queue now.
func (v checkReadiness) availability() (string, error) {
	self, peer := v.Receiver, v.PeerReceiver
	switch {
	case self == "ready" && peer == "ready":
		return "ready", nil
	case self == "unknown" || peer == "unknown":
		return "unknown", errCheckUnknown
	case self == "update_required" || peer == "update_required":
		return "update_required", errCheckUpgrade
	case self == "stopped" && peer == "stopped":
		return "stopped", errCheckOffline
	case self == "stopped" && peer == "ready":
		return "stopped", errCheckSelfOff
	case self == "ready" && peer == "stopped":
		return "stopped", errCheckPeerOff
	default:
		return "unknown", errCheckUnknown
	}
}

func (p *Profile) checkReady(ctx context.Context, target string) (checkReadiness, error) {
	var none checkReadiness
	if !validID.MatchString(target) && !(strings.HasPrefix(target, "@") && handle.MatchString(target[1:])) {
		return none, errCheckReadyUsage
	}
	if err := p.followIdentity(); err != nil {
		return none, err
	}
	pair, err := p.checkPair(target)
	if err != nil {
		return none, err
	}
	v, err := p.probeCheckReceivers(ctx, pair, time.Second)
	if err != nil {
		return none, err
	}
	if err := p.confirmCheck(ctx, target, pair); err != nil {
		return none, err
	}
	if err := p.followIdentity(); err != nil {
		return none, err
	}
	v.State, err = v.availability()
	if err != nil {
		v.ReceiverNotice = err.Error()
	} else {
		v.ReceiverNotice = "Both receivers match this client. Confirm the read and what may be sent separately in each chat."
	}
	return v, nil
}
