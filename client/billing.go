package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"
)

const billingUsage = `peerfinch billing DIR id
  peerfinch billing DIR connect
  peerfinch billing DIR grant FRIEND MONTH_CENTS SEND_CENTS MAX_CENTS_PER_GB
  peerfinch billing DIR status | pause | pay INVOICE_ID
Owner operations require PEERFINCH_SERVER and PEERFINCH_OWNER_FILE.
Keep this access file separate from the agent and its profile. Pay only opens
a checkout link. The owner confirms payment on the official checkout.`

var (
	errNoBudget = errors.New("relay needs an owner-approved budget")
	errLease    = errors.New("relay authorization expired")
	errBilling  = errors.New("billing service unavailable")
)

type relayDevice struct {
	Origin string `json:"origin"`
	Token  string `json:"token"`
}
type relayLease struct {
	Lease string `json:"lease"`
	Rate  int    `json:"rate"`
}
type meteredLink struct {
	ctx    context.Context
	client *http.Client
	device relayDevice
	lease  string
	rate   int
	relay  bool
}

func (p *Profile) relayFile() string { return filepath.Join(p.path, "relay-device.json") }

func (p *Profile) ownerKey(path, origin string) (string, error) {
	bad := errors.New("invalid owner file, use a private regular file outside the profile")
	if !filepath.IsAbs(path) {
		return "", bad
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1024 ||
		(runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return "", bad
	}
	full, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", bad
	}
	profile, err := filepath.EvalSymlinks(p.path)
	if err != nil {
		return "", bad
	}
	if runtime.GOOS == "windows" {
		profile = strings.ToLower(profile)
		full = strings.ToLower(full)
	}
	if rel, e := filepath.Rel(profile, full); e == nil && filepath.IsLocal(rel) {
		return "", bad
	}
	f, err := os.Open(path)
	if err != nil {
		return "", bad
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil || !os.SameFile(st, now) {
		return "", bad
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(raw) > 1024 {
		return "", bad
	}
	var permit struct {
		Origin string `json:"origin"`
		Key    string `json:"key"`
	}
	if json.Unmarshal(raw, &permit) != nil || !validHash.MatchString(permit.Key) || permit.Origin != origin {
		return "", bad
	}
	return permit.Key, nil
}
func (p *Profile) device(origin string) (relayDevice, error) {
	var d relayDevice
	if err := readJSON(p.relayFile(), &d); err != nil {
		return d, err
	}
	if !validHash.MatchString(d.Token) || d.Origin != origin {
		return relayDevice{}, errors.New("owner must reconnect relay access for this server")
	}
	return d, nil
}

func billingCall(ctx context.Context, client *http.Client, origin, token, action string, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, errBilling
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/billing/"+action, bytes.NewReader(body))
	if err != nil {
		return nil, errBilling
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", origin)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errBilling
	}
	defer resp.Body.Close()
	message, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(message) > 65536 || !json.Valid(message) {
		return nil, errBilling
	}
	var result struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(message, &result) != nil {
		return nil, errBilling
	}
	if resp.StatusCode != 200 || result.Error != "" {
		switch result.Error {
		case "budget_required", "budget_exceeded", "delivery_limit", "rate_changed", "account_suspended", "not_enrolled":
			return nil, errNoBudget
		case "lease_expired", "lease_invalid":
			return nil, errLease
		case "invoice_not_payable", "reconcile_before_retry", "rate_not_accepted", "contact_unavailable", "wrong_device", "existing_usage", "access_denied", "billing_disabled", "invoice_not_found":
			return nil, errors.New("billing: " + result.Error)
		}
		return nil, errBilling
	}
	return message, nil
}

func (p *Profile) billingCommand(ctx context.Context, args []string, out io.Writer) error {
	bad := errors.New(billingUsage)
	if len(args) == 0 {
		return bad
	}
	op := args[0]
	if op == "id" && len(args) == 1 {
		_, err := fmt.Fprintln(out, hash(p.card().Key))
		return err
	}
	sizes := map[string]int{"connect": 1, "grant": 5, "status": 1, "pause": 1, "pay": 2}
	if sizes[op] != len(args) {
		return bad
	}
	origin := os.Getenv("PEERFINCH_SERVER")
	if origin == "" {
		return errors.New("set PEERFINCH_SERVER to the verified billing origin")
	}
	r, err := route(origin, "direct", os.Getenv("PEERFINCH_PILOT"))
	if err != nil {
		return err
	}
	accessFile := os.Getenv("PEERFINCH_OWNER_FILE")
	if accessFile == "" {
		return errors.New("set PEERFINCH_OWNER_FILE outside the agent profile")
	}
	owner, err := p.ownerKey(accessFile, r.origin)
	if err != nil {
		return err
	}
	request := map[string]any{}
	var cred relayDevice
	switch op {
	case "connect":
		cred = relayDevice{r.origin, randomID() + randomID()}
		request["device"] = hash([]byte(cred.Token))
		request["id"] = hash(p.card().Key)
	case "grant":
		c, err := p.get(args[1])
		if err != nil || c.Policy == Blocked {
			return errBlocked
		}
		if _, err := p.device(r.origin); err != nil {
			return errors.New("connect this profile first")
		}
		request["recipient"] = hash(c.Key)
		for idx, key := range []string{"budget", "perSend", "rate"} {
			n, e := strconv.Atoi(args[idx+2])
			if e != nil || n <= 0 || n > 100000 {
				return bad
			}
			request[key] = n
		}
	case "pay":
		if !validID.MatchString(args[1]) {
			return bad
		}
		request["id"] = args[1]
	}
	client := signalingClient(ctx, r.local)
	defer client.CloseIdleConnections()
	result, err := billingCall(ctx, client, r.origin, owner, "owner/"+op, request)
	if err != nil {
		return err
	}
	if op == "pay" {
		var v struct {
			URL, ID string
			Amount  int
		}
		if json.Unmarshal(result, &v) != nil || v.ID != args[1] || v.Amount < 70 || v.Amount > 100000 {
			return errBilling
		}
		u, err := url.Parse(v.URL)
		if err != nil || !regexp.MustCompile(`^txn_[a-z0-9]{26}$`).MatchString(u.Query().Get("_ptxn")) ||
			v.URL != r.origin+"/checkout/?_ptxn="+u.Query().Get("_ptxn") {
			return errBilling
		}
		_, err = fmt.Fprintf(out, "Review the one-time charge of USD %d.%02d in a private browser.\n%s\n", v.Amount/100, v.Amount%100, v.URL)
		return err
	}
	var status struct {
		Account  string `json:"account"`
		Currency string `json:"currency"`
	}
	if json.Unmarshal(result, &status) != nil || status.Account != hash(p.card().Key) || status.Currency != "USD" {
		return errBilling
	}
	if op == "connect" {
		if err := writeJSON(p.relayFile(), cred); err != nil {
			return err
		}
	}
	var pretty bytes.Buffer
	if err = json.Indent(&pretty, result, "", "  "); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, pretty.String())
	return err
}

func isRelayPair(pair *webrtc.ICECandidatePair) (bool, error) {
	if pair == nil || pair.Local == nil || pair.Remote == nil || pair.Local.Typ == webrtc.ICECandidateTypeUnknown || pair.Remote.Typ == webrtc.ICECandidateTypeUnknown {
		return false, errors.New("route not confirmed")
	}
	return pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay, nil
}

func (e *endpoint) selectedRelay() (bool, error) {
	transport := e.pc.SCTP().Transport().ICETransport()
	pair, err := transport.GetSelectedCandidatePair()
	if err != nil {
		return false, err
	}
	return isRelayPair(pair)
}

func originalBytes(m Message) int64 {
	var n int64
	for _, f := range m.Files {
		n += int64(len(f.Bytes)) + f.Size
	}
	return n
}

// Only the local endpoint names the actual sender. An ICE offerer is not a payer.
func (t *transfer) usage(op string, m Message) error {
	n := originalBytes(m)
	b := t.billing
	if b == nil || !b.relay || n == 0 {
		return nil
	}
	left, right := t.p.card(), t.peer.Card
	if op == "received" {
		left, right = right, left
	}
	if left.Name != m.From || right.Name != m.To {
		return errProtocol
	}
	ref := hash([]byte(strings.Join([]string{"peerfinch/usage/v1", hash(left.Key), hash(right.Key), m.ID}, "\n")))
	response, err := billingCall(b.ctx, b.client, b.device.Origin, b.device.Token, "device/"+op, map[string]any{"lease": b.lease, "ref": ref, "bytes": n})
	if err != nil {
		return err
	}
	var result struct {
		State string
		Rate  int
	}
	if json.Unmarshal(response, &result) != nil {
		return errBilling
	}
	switch op {
	case "reserve":
		if result.State != "reserved" || result.Rate != b.rate {
			return errBilling
		}
	case "received":
		if result.State != "confirmed" {
			return errBilling
		}
	case "release":
		if result.State != "released" && result.State != "confirmed" {
			return errBilling
		}
	default:
		return errBilling
	}
	return nil
}
