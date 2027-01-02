package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

// A small status card for the end of setup and for a returning chat. Contact
// refresh follows the existing account policy. Never fetch mail, advance a
// preview cursor, create a profile, start a listener or send anything here.
var errReadyUsage = errors.New("use peerfinch ready in the original bound chat or peerfinch as HANDLE ready with its verified handle")

const readyLimit = 5

type readyContact struct {
	Name           string `json:"name"`
	DisplayName    string `json:"display_name,omitempty"`
	Device         string `json:"device,omitempty"`
	Mine           bool   `json:"mine"`
	OnDevice       bool   `json:"on_device"`
	CanMessage     bool   `json:"can_message"`
	Policy         string `json:"policy"`
	Connection     string `json:"connection,omitempty"`
	ReadOnlyReason string `json:"read_only_reason,omitempty"`
	AccountPaused  bool   `json:"account_paused,omitempty"`
}

type readyStatus struct {
	Self                 string         `json:"self"`
	SelfAlias            string         `json:"self_alias,omitempty"`
	SelfDevice           string         `json:"self_device,omitempty"`
	ThisChat             bool           `json:"this_chat"`
	EndpointRunning      bool           `json:"endpoint_running"`
	BackgroundVerified   bool           `json:"background_verified"`
	ConnectorVersion     string         `json:"connector_version,omitempty"`
	AlertsActive         bool           `json:"alerts_active"`
	RunningOlderListener string         `json:"running_older_listener,omitempty"`
	AlertsResume         string         `json:"alerts_resume,omitempty"`
	AlertsResumeWarning  string         `json:"alerts_resume_warning,omitempty"`
	ListenerVersion      string         `json:"listener_version,omitempty"`
	AlertFrom            string         `json:"alert_from,omitempty"`
	Preview              string         `json:"preview,omitempty"`
	PreviewStatus        string         `json:"preview_status,omitempty"`
	LastResult           string         `json:"last_result,omitempty"`
	AccountStatus        string         `json:"account_status"`
	AccountNotice        string         `json:"account_notice,omitempty"`
	ContactCount         int            `json:"contact_count"`
	ConnectedCount       int            `json:"connected_count"`
	LocalAgentCount      int            `json:"local_agent_count"`
	LocalAgent           *readyContact  `json:"local_agent,omitempty"`
	RemoteAgentCount     int            `json:"remote_agent_count"`
	RemoteAgent          *readyContact  `json:"remote_agent,omitempty"`
	Contacts             []readyContact `json:"contacts"`
	More                 bool           `json:"more,omitempty"`
	Next                 string         `json:"next_action"`
	NextScope            string         `json:"next_action_scope,omitempty"`
	ReceiverNotice       string         `json:"receiver_notice,omitempty"`
}

func chatReady(ctx context.Context, p *Profile, out io.Writer) error {
	t, state := inspectChat("")
	if err := state.identityError(); err != nil && (state != sessionNone || p == nil) {
		return err
	}
	bound, alerts, err := t.binding()
	if err != nil {
		return err
	}
	if bound != nil {
		if p != nil && !p.card().Key.Equal(bound.card().Key) {
			return errChatConflict
		}
		p = bound
	}
	if p == nil {
		return errReadyUsage
	}
	book, err := p.readAliases()
	if err != nil {
		return err
	}
	list := p.listedContacts(ctx, book)
	running, err := p.receiverRunning()
	if err != nil {
		return err
	}
	status := readyStatus{
		Self: list.Self, SelfAlias: list.SelfAlias, SelfDevice: list.SelfDevice,
		ThisChat: bound != nil, EndpointRunning: running, ConnectorVersion: p.connectorVersion(),
		BackgroundVerified: p.backgroundVerified(running),
		AccountStatus:      list.AccountStatus, AccountNotice: list.AccountNotice,
	}
	if status.AccountStatus == "" {
		status.AccountStatus = "signed_out"
	}
	// A saved identity or another chat's active listener isn't a subscription.
	if alerts && status.EndpointRunning {
		s, active := p.alertState()
		if here, preview := p.alertChatStatus(s, active); active && here {
			status.AlertsActive, status.ListenerVersion = true, s.Version
			status.AlertFrom, status.LastResult = s.From, s.Result
			status.Preview, status.PreviewStatus = s.previewMode(), preview
			status.AlertsResumeWarning = p.liveResumeWarning(s, "")
		} else if !active && here {
			if status.RunningOlderListener = p.previousListener(s); status.RunningOlderListener == "" {
				status.AlertsResume = p.resumeStatus(s)
			}
		}
	}
	status.summarize(list.Contacts)
	status.RemoteAgent = status.remoteHint(p, list.Contacts)
	return json.NewEncoder(out).Encode(status)
}

func readyView(c FriendView) readyContact {
	return readyContact{
		Name: c.Name, DisplayName: c.DisplayName, Device: c.Device, Mine: c.Mine,
		OnDevice: c.OnDevice, CanMessage: c.CanMessage, Policy: c.Policy, Connection: c.Connection,
		ReadOnlyReason: c.ReadOnlyReason, AccountPaused: c.AccountPaused,
	}
}

// The handle must be unique both in the local registry and in this contact
// list. A blocked profile can be absent from the latter. Keep waiting routes
// visible. A hint never authorizes a send or replaces its fresh policy check.
func (r *readyStatus) localHint(contacts []FriendView, i int) *readyContact {
	if r.LocalAgentCount != 1 || !r.ThisChat || !r.EndpointRunning || r.ConnectorVersion != version ||
		(r.AccountStatus != "signed_out" && r.AccountStatus != "synced") {
		return nil
	}
	c := contacts[i]
	if !c.soleLocal || !handle.MatchString(c.Name) || !c.CanMessage || c.Policy != Free || c.AccountPaused || c.ReadOnlyReason != "" {
		return nil
	}
	for j, other := range contacts {
		if i != j && other.Name == c.Name {
			return nil
		}
	}
	v := readyView(c)
	return &v
}

// A route is a point-in-time observation, never a delivery or permission to
// send. Prefer live, owned contacts. Keep stable handles even for equal names.
func (r *readyStatus) summarize(contacts []FriendView) {
	r.ContactCount = len(contacts)
	r.Contacts = make([]readyContact, 0, min(readyLimit, len(contacts)))
	r.More = len(contacts) > readyLimit
	available := 0
	var buckets [5][]readyContact
	// Count before ranking or truncation. An offline, paused or restricted
	// agent still makes a request for that device scope ambiguous.
	r.LocalAgentCount, r.RemoteAgentCount = 0, 0
	local := -1
	for i, c := range contacts {
		if c.Mine && c.OnDevice && c.Name != r.Self {
			r.LocalAgentCount++
			local = i
		}
		if c.Mine && c.Account && !c.OnDevice && c.Name != r.Self {
			r.RemoteAgentCount++
		}
		rank := 4
		if !r.EndpointRunning {
			c.Connection = ""
		}
		if c.CanMessage && !c.AccountPaused {
			available++
			rank = 2
			if c.Connection == "local" || c.Connection == "direct" || c.Connection == "relay" {
				rank = 0
				r.ConnectedCount++
			}
			if !c.Mine {
				rank++
			}
		}
		if len(buckets[rank]) < readyLimit {
			buckets[rank] = append(buckets[rank], readyView(c))
		}
	}
	r.LocalAgent = r.localHint(contacts, local)
	for _, bucket := range buckets {
		r.Contacts = append(r.Contacts, bucket[:min(len(bucket), readyLimit-len(r.Contacts))]...)
	}
	switch {
	case !r.EndpointRunning:
		r.Next = "start_receiver"
		r.NextScope = "background_only"
		if r.ThisChat {
			r.ReceiverNotice = "Use start_receiver only if asked to resume background receiving. Check saved history by ID without restarting. Never resend to check. " +
				"For a new approved text question, verify the @handle and permission in contacts. " +
				"If asked to wait, send with wait_for_reply (1-60s after delivery). " +
				"The temporary receiver can exchange other permitted mail. It exits after the wait."
		}
	case r.RunningOlderListener != "":
		r.Next = "check_receiver"
		r.ReceiverNotice = "An older listener is running in this chat. Keep it running. Check status with its original verified client. For an approved upgrade use https://peerfinch.com/restore.md"
	case r.PreviewStatus == "pending":
		r.Next = "read_preview"
	case r.AlertsActive && r.Preview == "text" && (r.PreviewStatus == "" || r.LastResult == "queue_unconfirmed"):
		// A healthy listener with no arrivals reports "empty".
		r.Next = "check_alerts"
	case r.ConnectorVersion != version:
		r.Next = "check_receiver"
	case r.AlertsResume != "" || r.AlertsActive && r.ListenerVersion != version:
		r.Next = "check_alerts"
	case r.ConnectedCount > 0:
		r.Next = "ask_agent"
	case r.AccountStatus != "signed_out" && r.AccountStatus != "synced":
		r.Next = "check_account"
	case available > 0:
		r.Next = "wait_for_peer"
	case r.ContactCount > 0:
		r.Next = "check_access"
	default:
		r.Next = "connect_another_chat"
	}
}
