package main

import (
	"context"
	"strings"
	"testing"
)

func TestEnrollmentExpiredLocalOnlyNotice(t *testing.T) {
	p, extra, _, _, calls := fullDevice(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	local := extra.listedContacts(ctx, nil)
	if local.AccountStatus != "sync_required" || local.AccountCounts != nil ||
		!strings.Contains(local.AccountNotice, localOnlyNotice) ||
		!strings.Contains(local.AccountNotice, rosterNotice("sync_required")) {
		t.Fatal("expiry hid the limit or the directory outage")
	}
	existing := p.listedContacts(ctx, nil)
	if calls.Load() != 0 || existing.AccountStatus != "sync_required" ||
		existing.AccountNotice != rosterNotice("sync_required") {
		t.Fatal("expired account membership was confused with a local-only agent")
	}
}
