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
	Self             string         `json:"self"`
	SelfAlias        string         `json:"self_alias,omitempty"`
	SelfDevice       string         `json:"self_device,omitempty"`
	ThisChat         bool           `json:"this_chat"`
	EndpointRunning  bool           `json:"endpoint_running"`
	ConnectorVersion string         `json:"connector_version,omitempty"`
	AlertsActive     bool           `json:"alerts_active"`
	AlertsResume     string         `json:"alerts_resume,omitempty"`
	ListenerVersion  string         `json:"listener_version,omitempty"`
	AlertFrom        string         `json:"alert_from,omitempty"`
	Preview          string         `json:"preview,omitempty"`
	PreviewStatus    string         `json:"preview_status,omitempty"`
	LastResult       string         `json:"last_result,omitempty"`
	AccountStatus    string         `json:"account_status"`
	AccountNotice    string         `json:"account_notice,omitempty"`
	ContactCount     int            `json:"contact_count"`
	ConnectedCount   int            `json:"connected_count"`
	Contacts         []readyContact `json:"contacts"`
	More             bool           `json:"more,omitempty"`
	Next             string         `json:"next_action"`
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
	status := readyStatus{
		Self: list.Self, SelfAlias: list.SelfAlias, SelfDevice: list.SelfDevice,
		ThisChat: bound != nil, EndpointRunning: p.running(), ConnectorVersion: p.connectorVersion(),
		AccountStatus: list.AccountStatus, AccountNotice: list.AccountNotice,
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
		} else if !active && here {
			status.AlertsResume = p.resumeStatus(s)
		}
	}
	status.summarize(list.Contacts)
	return json.NewEncoder(out).Encode(status)
}

// A route is a point-in-time observation, never a delivery or permission to
// send. Prefer live, owned contacts. Keep stable handles even for equal names.
func (r *readyStatus) summarize(contacts []FriendView) {
	r.ContactCount = len(contacts)
	r.Contacts = make([]readyContact, 0, min(readyLimit, len(contacts)))
	r.More = len(contacts) > readyLimit
	available := 0
	var buckets [5][]readyContact
	for _, c := range contacts {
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
			buckets[rank] = append(buckets[rank], readyContact{
				Name: c.Name, DisplayName: c.DisplayName, Device: c.Device, Mine: c.Mine,
				OnDevice: c.OnDevice, CanMessage: c.CanMessage, Policy: c.Policy, Connection: c.Connection,
				ReadOnlyReason: c.ReadOnlyReason, AccountPaused: c.AccountPaused,
			})
		}
	}
	for _, bucket := range buckets {
		r.Contacts = append(r.Contacts, bucket[:min(len(bucket), readyLimit-len(r.Contacts))]...)
	}
	switch {
	case !r.EndpointRunning:
		r.Next = "start_receiver"
	case r.PreviewStatus == "pending":
		r.Next = "read_preview"
	case r.AlertsActive && r.Preview == "text" && r.PreviewStatus == "":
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
