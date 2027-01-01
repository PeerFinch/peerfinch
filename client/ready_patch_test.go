//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	patchMatch     = "ready --from-patch --approved"
	patchEligible  = "ready --from-patch --receipt-only --approved"
	eligibleOutput = `{"state":"eligible"}`
)

func matchProbeJSON(t *testing.T, data any) string {
	t.Helper()
	b, err := json.Marshal(data)
	must(t, err)
	return string(b)
}
func checkPatchMatch(t *testing.T, cmd, body, want string) {
	t.Helper()
	var out bytes.Buffer
	err := selectAgent(t.Context(), strings.Fields(cmd), strings.NewReader(body), &out)
	if want == "" {
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "PFR-") || strings.Contains(err.Error(), "NO_EXPORT") {
			t.Fatal("unverified review disclosed a match or private data")
		}
		return
	}
	must(t, err)
	if out.String() != want+"\n" {
		t.Fatal("unexpected result from " + cmd)
	}
}

func TestReadyFromPatchSelectsReviewerOnly(t *testing.T) {
	ask := patchFixture(t)
	a, _ := readyQuestionChats(t)
	read, result := askPatch(t, ask)
	body := matchProbeJSON(t, result)
	checkPatchMatch(t, patchEligible, body, "")
	entryHost(t, entryB)
	reply := readPatch(t, read)
	entryHost(t, entryA)
	checkPatchMatch(t, patchMatch, body, "")
	entryHost(t, entryB)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	checkPatchMatch(t, patchMatch, body, "")
	checkPatchMatch(t, patchEligible, body, "")
	entryHost(t, entryA)
	ready := readyQuestionCLI(t, "ready")
	expected := matchProbeJSON(t, matchedReviewer{ready, "staged_receipt"})
	cfg := &Profile{path: filepath.Dir(a.owner)}
	before := taskHistoryDisk(t, cfg)
	checkPatchMatch(t, patchEligible, body, eligibleOutput)
	checkPatchMatch(t, patchMatch, body, expected)
	if !maps.Equal(before, taskHistoryDisk(t, cfg)) {
		t.Fatal("changed local data")
	}
	// It is a connection check, not permission to store or send.
	scope, err := reviewerHere()
	must(t, err)
	if _, err := os.Lstat(scope.path()); !os.IsNotExist(err) {
		t.Fatal("implicitly stored reviewer")
	}
	// No dependency on Git or selected file contents, even after a restage.
	stagePatchFix(t, "Correct after review.")
	expectPatch(t, result, patchResult{State: "changed"}, "result")
	t.Setenv("PATH", t.TempDir())
	must(t, os.Remove(patchDoc))
	checkPatchMatch(t, patchMatch, body, expected)
	storedReviewer(t, scope, ready)
	must(t, patchCommand(t.Context(), []string{"forget", "--approved"}, strings.NewReader(matchProbeJSON(t, patchInput{ResultCode: result.ResultCode})), io.Discard))
	checkPatchMatch(t, patchEligible, body, "")
	checkPatchMatch(t, patchMatch, body, "")
	if r, err := scope.apply(t.Context(), "show", "", "", true); err != nil || r != ready {
		t.Fatal("deleted separately approved reviewer")
	}
}

func TestReadyFromPatchNoProfile(t *testing.T) {
	ask := patchFixture(t)
	entryHost(t, entryA)
	read, result := askPatch(t, ask)
	entryHost(t, entryB)
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	entryHost(t, entryA)
	body := matchProbeJSON(t, result)
	checkPatchMatch(t, patchEligible, body, eligibleOutput)
	checkPatchMatch(t, patchMatch, body, "")
	entryHost(t, strings.ToUpper(entryA))
	checkPatchMatch(t, patchEligible, body, "")
	entryHost(t, entryA)
	t.Chdir(t.TempDir())
	checkPatchMatch(t, patchEligible, body, "")
}

func TestReadyFromPatchRejectsInvalidInput(t *testing.T) {
	ask := patchFixture(t)
	readyQuestionChats(t)
	read, result := askPatch(t, ask)
	entryHost(t, entryB)
	reply := readPatch(t, read)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	entryHost(t, entryA)
	good := matchProbeJSON(t, result)
	checkPatchMatch(t, patchEligible, good, eligibleOutput)
	for _, s := range []string{"ready --from-patch", "ready --from-patch --receipt-only", "ready --from-patch --approved --receipt-only", "ready --from-patch --approved --approved", "ready --from-patch --approved extra", "ready --from-once --approved", "ready --from-once --receipt-only --approved"} {
		checkPatchMatch(t, s, good, "")
	}
	for _, s := range []string{"", "{}", good + good, good + "x", strings.Repeat(" ", 42000) + good, matchProbeJSON(t, read), matchProbeJSON(t, reply),
		strings.Replace(good, patchDoc, patchNeighbor, 1), strings.Replace(good, "\"files\":", "\"files\":[],\"files\":", 1), strings.Replace(good, "result_code", "Result_Code", 1), strings.Replace(good, "PFR-", "PFP-", 1), strings.Replace(good, result.ResultCode, "PFR-"+strings.Repeat("0", 32), 1), strings.Replace(good, "{", "{\"text\":\"private\",", 1)} {
		checkPatchMatch(t, patchMatch, s, "")
		checkPatchMatch(t, patchEligible, s, "")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if readyFromPatch(ctx, strings.NewReader(good), io.Discard, false) == nil || readyFromPatch(t.Context(), nil, io.Discard, false) == nil || readyFromPatch(t.Context(), strings.NewReader(good), nil, true) == nil {
		t.Fatal("invalid match request")
	}
}

func TestReadyFromPatchCurrentRound(t *testing.T) {
	ask := patchFixture(t)
	readyQuestionChats(t)
	read, result := askPatch(t, ask)
	entryHost(t, entryB)
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	entryHost(t, entryA)
	answer := matchProbeJSON(t, matchedReviewer{readyQuestionCLI(t, "ready"), "staged_receipt"})
	first := matchProbeJSON(t, result)
	result.Round, read.Round = 2, 2
	second := matchProbeJSON(t, result)
	checkPatchMatch(t, patchMatch, first, answer)
	checkPatchMatch(t, patchMatch, second, "")
	stagePatchFix(t, "After addressing the first comment.")
	req := result
	req.Text = patchFixQuestion
	_, err := invokePatch(t.Context(), req, "recheck")
	must(t, err)
	checkPatchMatch(t, patchMatch, first, "")
	checkPatchMatch(t, patchMatch, second, "")
	entryHost(t, entryB)
	_, err = invokePatch(t.Context(), readPatchFix(t, read), "reply")
	must(t, err)
	entryHost(t, entryA)
	checkPatchMatch(t, patchEligible, first, "")
	checkPatchMatch(t, patchMatch, first, "")
	checkPatchMatch(t, patchMatch, second, answer)
}

func TestReadyFromPatchReceiptLifetime(t *testing.T) {
	ask := patchFixture(t)
	readyQuestionChats(t)
	read, result := askPatch(t, ask)
	entryHost(t, entryB)
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	entryHost(t, entryA)
	body := matchProbeJSON(t, result)
	path, key := patchLocation(t, read)
	var original patchRecord
	must(t, exchangeRecord(path, handoffLimit, &original))
	checkPatchMatch(t, patchEligible, body, eligibleOutput)
	for _, kind := range []string{"expired", "without an identified reviewer", "damaged", "without an identified asker", "another workspace"} {
		r := original
		switch kind {
		case "expired":
			r.Question.Expires = time.Now().UnixMilli() - 1
			r.Question.Created = r.Question.Expires - patchTTL
		case "without an identified reviewer":
			r.Reviewer = patchUnbound
		case "without an identified asker":
			r.Question.Owner = patchUnbound
		case "another workspace":
			r.Question.Workspace = hash([]byte("another"))
		}
		if kind == "damaged" {
			r.Digest = strings.Repeat("0", 64)
		} else {
			r.Digest = r.digest(key)
		}
		must(t, writeJSON(path, r))
		checkPatchMatch(t, patchEligible, body, "")
		checkPatchMatch(t, patchMatch, body, "")
	}
}
