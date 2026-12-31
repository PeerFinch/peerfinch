package main

import (
	"os"
	"path/filepath"
	"time"
)

const followTaskReportNotice = " Task state is the last recorded step. Acceptance alone shows no start. Current execution is unknown. " +
	"last_report is the assignee's last linked report in sequence. sent_at uses the sender's clock when present. " +
	"received_at is local receipt time. updated is local activity only. Never resume or claim from this list."

const followTaskResumeNotice = " For ask_owner_to_resume, recheck private task status in the original chat. Ask for fresh approval only if can_resume."

type followTaskReport struct {
	Op         string `json:"op"`
	SentAt     int64  `json:"sent_at,omitempty"`
	ReceivedAt int64  `json:"received_at"`
}

// The reducer selects the last contiguous step even if later posts arrived
// first. A failed delivery, local clarification answer or observer's post
// cannot supply a report on behalf of the assignee.
func lastTaskReport(s GroupTaskStatus, reports map[string]followTaskReport) *followTaskReport {
	m := s.LastUpdate
	if s.State == "completed" {
		m = s.Summary
	}
	if m == nil || m.From != s.Assignee || m.Task == nil || m.Task.TaskID != s.TaskID {
		return nil
	}
	r, ok := reports[m.ID]
	if !ok || r.Op != m.Task.Op || r.ReceivedAt != m.Created {
		return nil
	}
	return &r
}

// Read only the local dispatch binding. The detail operation can open
// file receipts, whereas a follow-up must never read any attachment here.
func (p *Profile) followDispatchNext(g *groupState, s GroupTaskStatus, next string) string {
	const check = "check_task_status"
	path := p.dispatchPath(s.GroupID, s.TaskID)
	if ok, _ := followDirExists(filepath.Dir(path)); !ok {
		return check
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || !privateAccountDir(before) {
		return check
	}
	var grant dispatchGrant
	var allowed, canResume bool
	if g.privatePeer != "" {
		grant, allowed, canResume = p.privateTaskAccess(g, s)
	} else {
		grant, allowed = p.dispatchPermission(g, s)
	}
	if !allowed && !canResume || s.State == "in_progress" && !grant.Claimed {
		return check
	}
	if g.privatePeer != "" && s.State == "in_progress" {
		// A reservation can survive an interrupted handoff. Missing originals
		// would make status fail. Leave file inspection to the exact lookup.
		files, err := p.reservedFiles(g, "", s.TaskID)
		if err != nil {
			return check
		}
		for _, id := range files {
			if !p.regularMessage("sent", id) {
				return check
			}
		}
	}
	// Grants are replaced atomically. Fail closed if a stop, restart or
	// another local transition overlaps this read. Never take a write lock.
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) || grant.Expires <= time.Now().Unix() {
		return check
	}
	if a, active := p.alertState(); !active || a.ID != grant.Run || a.Session != grant.Session {
		return check
	}
	if busy, err := p.lockHeld(".groups.lock"); err != nil || busy {
		return check
	}
	if canResume {
		return "ask_owner_to_resume"
	}
	return next
}
