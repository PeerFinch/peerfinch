package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

var (
	errOnceUsed    = errors.New("one-time relay permission already used")
	errRetryLimit  = errors.New("daily retry cap reached")
	errEmptyPack   = errors.New("not enough prepaid relay data")
	errPackLimit   = errors.New("prepaid relay permission or limit required")
	errHeld        = errors.New("relay data already reserved")
	errAlreadyUsed = errors.New("delivery already confirmed")
)

func originalBytes(m Message) int64 {
	var n int64
	for _, f := range m.Files {
		n += int64(len(f.Bytes)) + f.Size
	}
	return n
}

// The account service sees neither the envelope ID nor its digest. Both
// endpoints derive the same reference from the authenticated direction.
func deliveryRef(from, to ed25519.PublicKey, id string) string {
	return hash([]byte(strings.Join([]string{"PeerFinch prepaid v1", hash(from), hash(to), id}, "\n")))
}

type packJobs struct {
	ctx                           context.Context
	supported, sending, receiving bool
	done                          chan packResult
	wg                            sync.WaitGroup
}
type packResult struct {
	sender, retry bool
	id            string
	err           error
}
type relayTicket struct {
	ID, Send, Receive string
	Expires           int64
}

// Only a grant created by the owner in an authenticated browser can select
// prepaid relay. A saved grant is a hint. The service checks the live grant
// and the sending device again before issuing either one-use capability.
func (t *transfer) packPermission() (deviceSession, string) {
	if t.p.owner == "" {
		return deviceSession{}, ""
	}
	s, err := readSession(t.p.owner)
	if err != nil || s.UID == "" {
		return deviceSession{}, ""
	}
	d := cachedDirectory(t.p.owner, s.Local)
	if d.UID == s.UID && d.Device == s.Device {
		for _, p := range d.Permits {
			// A direct connection stays free. Only the owner's explicit choice
			// of a dedicated relay for the next file can select a different path.
			if t.via == "direct" && !p.Once {
				continue
			}
			if p.Agent.Equal(t.p.card().Key) && p.Key.Equal(t.peer.Key) {
				return s, p.ID
			}
		}
	}
	return deviceSession{}, ""
}

func (t *transfer) startPack(f frame, m Message, body []byte) (bool, error) {
	s, permit := t.packPermission()
	if permit == "" {
		return false, nil
	}
	wait := func(state string) (bool, error) {
		t.outgoing = frame{}
		if t.deferred == nil {
			t.deferred = make(map[string]time.Time)
		}
		t.deferred[f.ID] = time.Now().Add(30 * time.Second)
		if err := t.state(f, state); err != nil {
			return true, err
		}
		return true, t.send(f.as("abort"))
	}
	if !t.jobs.supported {
		return wait("awaiting_relay_update")
	}
	ref := deliveryRef(t.p.card().Key, t.peer.Key, m.ID)
	var ticket relayTicket
	err := s.request(t.jobs.ctx, "device/reserve", map[string]any{
		"agent": t.p.card().Key, "key": t.peer.Key, "permit": permit, "ref": ref, "bytes": originalBytes(m),
	}, &ticket)
	switch {
	case errors.Is(err, errOnceUsed):
		return false, nil
	case errors.Is(err, errRetryLimit):
		return wait("awaiting_relay_retry")
	case errors.Is(err, errEmptyPack):
		return wait("awaiting_top_up")
	case errors.Is(err, errPackLimit):
		return wait("awaiting_relay_permission")
	case errors.Is(err, errAlreadyUsed):
		return wait("awaiting_receipt")
	case err != nil:
		return wait("awaiting_relay")
	}
	if !validID.MatchString(ticket.ID) || !validHash.MatchString(ticket.Send) || !validHash.MatchString(ticket.Receive) {
		return true, errProtocol
	}
	release := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_ = s.request(ctx, "device/release", map[string]any{"id": ticket.ID, "ref": ref}, nil)
	}
	signal := f.as("pack")
	signal.Data = []byte(ticket.ID + ticket.Receive)
	if err := t.send(signal); err != nil {
		release()
		return true, err
	}
	t.jobs.sending = true
	t.outgoing = frame{}
	sub := &transfer{p: t.p, peer: t.peer, via: "prepaid", replies: t.replies, packID: ticket.ID, outgoing: f, body: body, hold: m}
	t.jobs.launch(sub, m.ID, ticket.Send, release)
	return true, nil
}

func (t *transfer) receivePack(f frame) error {
	id, capability := string(f.Data[:32]), string(f.Data[32:])
	if !validID.MatchString(id) || !validHash.MatchString(capability) || t.recv.Len() != 0 || t.jobs.receiving {
		return errProtocol
	}
	t.incoming = frame{}
	t.jobs.receiving = true
	sub := &transfer{p: t.p, peer: t.peer, via: "prepaid", replies: t.replies, packID: id, incoming: f.as("offer")}
	t.jobs.launch(sub, f.ID, capability, nil)
	return nil
}

// A separate pipe for one attachment bundle keeps concurrent text and
// opposite-direction deliveries on the free link. The parent owns all flags.
func (jobs *packJobs) launch(t *transfer, id, capability string, release func()) {
	jobs.wg.Add(1)
	go func() {
		defer jobs.wg.Done()
		defer t.close()
		sender := release != nil
		finished, retry, err := t.runPack(jobs.ctx, capability, sender)
		// Once finish is on the wire, a lost ACK is ambiguous. Re-offer only
		// the message ID. A saved receiver can post the same receipt again.
		if sender && !finished {
			release()
		}
		select {
		case jobs.done <- packResult{sender: sender, id: id, retry: retry, err: err}:
		case <-jobs.ctx.Done():
		}
	}()
}

func (t *transfer) runPack(ctx context.Context, capability string, sender bool) (bool, bool, error) {
	origin, err := cloudOrigin()
	if err != nil {
		return false, false, err
	}
	role := "receive"
	if sender {
		role = "send"
	}
	client := signalingClient(ctx, origin != accountOrigin)
	defer client.CloseIdleConnections()
	join, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(join, "ws"+strings.TrimPrefix(origin, "http")+"/api/billing/stream",
		&websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{
			"Authorization": {"Bearer " + capability}, "X-Peerfinch-Transfer": {t.packID}, "X-Peerfinch-Side": {role},
		}})
	if err != nil {
		return false, false, errCloud
	}
	defer ws.CloseNow()
	ws.SetReadLimit(64 << 10)
	typ, data, err := ws.Read(join)
	if err != nil || typ != websocket.MessageText || string(data) != "paired" {
		return false, false, errCloud
	}
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	ws.SetReadLimit(64 << 10)
	if err = conn.SetDeadline(time.Now().Add(40 * time.Second)); err != nil {
		return false, false, err
	}
	tunnel, err := friendTLS(join, conn, t.p, t.peer.Card, sender)
	if err != nil {
		return false, false, err
	}
	cancel()
	// A separate file stream must also negotiate the reply envelope.
	t.replies = t.replies && supportsReplies(tunnel)
	return t.pipe(tunnel, sender)
}

// Frames share the normal file verification, resume and atomic inbox write.
// The small credit window bounds unacknowledged data at the live relay.
const pipeWindow = 64

func (t *transfer) pipe(c net.Conn, sender bool) (finished, retry bool, err error) {
	write := func(b []byte) error {
		if err := c.SetWriteDeadline(time.Now().Add(110 * time.Second)); err != nil {
			return err
		}
		return putPacket(c, b)
	}
	read := func() ([]byte, error) {
		if err := c.SetReadDeadline(time.Now().Add(110 * time.Second)); err != nil {
			return nil, err
		}
		return getPacket(c)
	}
	expect := func(code byte) error {
		b, err := read()
		if err != nil {
			return err
		}
		if len(b) != 1 || b[0] != code {
			return errProtocol
		}
		return nil
	}
	last := ""
	t.send = func(f frame) error {
		b, err := encodeFrame(f)
		if err != nil {
			return err
		}
		last = f.Type
		if sender && f.Type == "finish" {
			finished = true
		}
		return write(b)
	}
	if sender && !t.supportsMessage(t.hold) {
		if err := t.state(t.outgoing, "awaiting_peer_upgrade"); err != nil {
			return false, false, err
		}
		return false, true, t.send(t.outgoing.as("abort"))
	}
	count := 0
	for {
		last = ""
		if sender {
			if !t.hasData() {
				return finished, false, errProtocol
			}
			if err = t.sendPart(); err != nil {
				return finished, false, err
			}
			switch last {
			case "chunk", "binary":
				count++
				if count%pipeWindow == 0 {
					if err = expect(1); err != nil {
						return false, false, err
					}
				}
				continue
			case "abort":
				return false, false, nil
			case "finish", "manifest":
			default:
				return finished, false, errProtocol
			}
		}
		b, err := read()
		if err != nil {
			return finished, false, err
		}
		var f frame
		if b[0] == 0 {
			f.Type = "binary"
		} else if json.Unmarshal(b, &f) != nil {
			return finished, false, errProtocol
		}
		if sender {
			if !(last == "finish" && f.Type == "ack" || last == "manifest" && (f.Type == "capacity" || f.Type == "resume")) {
				return finished, false, errProtocol
			}
		} else if !(b[0] == 0 || f.Type == "chunk" || f.Type == "manifest" || f.Type == "abort" || f.Type == "finish") {
			return false, false, errProtocol
		}
		if err = t.acceptPacket(b); err != nil {
			return finished, false, err
		}
		if sender {
			if f.Type != "resume" {
				return finished, f.Type == "capacity", write([]byte{2})
			}
		} else {
			switch {
			case last == "ack" || last == "capacity":
				return false, false, expect(2)
			case f.Type == "abort":
				return false, false, nil
			case f.Type == "chunk" || f.Type == "binary":
				count++
				if count%pipeWindow == 0 {
					if err = write([]byte{1}); err != nil {
						return false, false, err
					}
				}
			}
		}
	}
}

func (t *transfer) confirmSaved(id string, m Message) error {
	origin, err := cloudOrigin()
	if err != nil || !validID.MatchString(id) {
		return errProtocol
	}
	ref := deliveryRef(t.peer.Key, t.p.card().Key, m.ID)
	n := originalBytes(m)
	statement := strings.Join([]string{"PeerFinch prepaid receipt v1", id, ref, strconv.FormatInt(n, 10)}, "\n")
	body, err := json.Marshal(map[string]any{"id": id, "ref": ref, "bytes": n, "signature": ed25519.Sign(t.p.self.Key, []byte(statement))})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/billing/received", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := signalingClient(ctx, origin != accountOrigin)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return errCloud
	}
	defer resp.Body.Close()
	var result struct{ State, Error string }
	if json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&result) != nil {
		return errCloudData
	}
	if resp.StatusCode == 404 && result.Error == "unknown_delivery" {
		return nil
	}
	if resp.StatusCode != 200 || (result.State != "used" && result.State != "expired" && result.State != "released") {
		return errCloud
	}
	return nil
}

func (t *transfer) completePack(result packResult) error {
	if result.sender {
		t.jobs.sending = false
	} else {
		t.jobs.receiving = false
	}
	if result.err != nil {
		return result.err
	}
	if result.retry {
		if t.deferred == nil {
			t.deferred = map[string]time.Time{}
		}
		t.deferred[result.id] = time.Now().Add(30 * time.Second)
	}
	return nil
}
