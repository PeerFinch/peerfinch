package main

import (
	"errors"
	"os"
)

// Local guidance only. The sender's endpoint can be running even when a
// network is down. Neither the contact policy nor a route proves delivery.
type PendingDelivery struct {
	SenderEndpointRunning *bool  `json:"sender_endpoint_running,omitempty"`
	NextAction            string `json:"next_action"`
	Notice                string `json:"notice"`
}

func (p *Profile) pendingDelivery(e Entry) *PendingDelivery {
	if e.State != "queued" && e.State != "awaiting_receipt" ||
		!p.directPair(e, "sent", e.Message.ID, e.Message.To, e.PeerFingerprint) {
		return nil
	}
	c, err := p.get(e.Message.To)
	if err != nil || c.Policy == Blocked || hash(c.Key) != e.PeerFingerprint {
		return nil
	}
	if e.Handoff != nil {
		return &PendingDelivery{NextAction: "local_pickup", Notice: "Left for pickup on this computer. Ask the original recipient to pick it up here. No receiver or invitation needed. Do not resend."}
	}
	const resume = " Both original agents must be online at the same time. Check history with the original sent ID. Do not resend."
	note := "Queued on this sender's device. Delivery is unconfirmed."
	if e.State == "awaiting_receipt" {
		note = "Waiting for a receipt. The recipient may already have saved the message."
	}
	if e.Foreground {
		if p.foregroundStopped(e) != "" {
			return &PendingDelivery{NextAction: "check_delivery", Notice: note + " This review can no longer be verified as active. Check the original receipt. Do not resend."}
		}
		return &PendingDelivery{NextAction: "review_foreground", Notice: note + " With permission, both chats can resume review read with the same code and --foreground. Do not resend."}
	}
	// Observe the existing lock without creating a file on a read-only query.
	lock, err := p.openProfileLock(endpointLockFile, os.O_RDWR)
	if lock != nil {
		_ = lock.Close()
	}
	running := errors.Is(err, errBusy)
	if err != nil && !running && !os.IsNotExist(err) {
		return &PendingDelivery{NextAction: "check_sender", Notice: note + " Check the original sender's endpoint status." + resume}
	}
	hint := &PendingDelivery{SenderEndpointRunning: &running, NextAction: "keep_both_online"}
	if !running {
		hint.NextAction = "start_sender"
		note += " The sender is stopped. With permission, restart the original sender on this device."
	}
	hint.Notice = note + resume
	return hint
}
