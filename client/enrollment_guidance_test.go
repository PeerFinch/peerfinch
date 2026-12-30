package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnrollmentGuidanceOnlyForRunningMismatch(t *testing.T) {
	p, extra, _, _, calls := fullDevice(t)
	notice := func() string {
		t.Helper()
		var buf bytes.Buffer
		must(t, cloudReport(p.owner, false, false, &buf))
		var status struct {
			Notice string `json:"account_notice"`
		}
		must(t, json.Unmarshal(buf.Bytes(), &status))
		return status.Notice
	}
	otherLock := filepath.Join(extra.path, endpointLockFile)
	if !strings.Contains(notice(), "local only") {
		t.Fatal("missing local-only notice")
	}
	if _, e := os.Lstat(otherLock); !os.IsNotExist(e) {
		t.Fatal("status created an endpoint lock")
	}
	held, err := p.endpointLock()
	must(t, err)
	defer held.Close()
	marker := filepath.Join(p.path, connectorFile)
	must(t, writeJSON(marker, connectorMarker))
	if strings.Contains(notice(), "Automatic") {
		t.Fatal("matching receiver shown as stale")
	}
	must(t, writeJSON(marker, "old/groups-7"))
	if n := notice(); !strings.Contains(n, "@deck") || !strings.Contains(n, "attached listener") {
		t.Fatal("missing host-managed upgrade guidance")
	}
	id := randomID()
	must(t, writeJSON(filepath.Join(p.path, startFile), id))
	must(t, writeJSON(filepath.Join(p.path, readyFile), id))
	if !strings.Contains(notice(), "as deck refresh") {
		t.Fatal("missing background upgrade guidance")
	}
	a, err := loadOwner(p.owner)
	must(t, err)
	if extra.enrollmentNotice(a) != localOnlyNotice {
		t.Fatal("unrelated receiver information in a new local identity")
	}
	must(t, held.Close())
	if strings.Contains(notice(), "Automatic") || calls.Load() != 0 {
		t.Fatal("stale marker treated as a live receiver or status initiated a sync")
	}
}
