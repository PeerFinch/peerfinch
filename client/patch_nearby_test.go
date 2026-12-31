//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPatchNearbyConsent(t *testing.T) {
	newStagedRepo(t)
	var out bytes.Buffer
	for _, flags := range []string{
		"ask --nearby", "read --nearby", "ask --approved --nearby", "read --nearby=40 --approved",
		"ask --nearby --nearby --approved", "read --nearby --nearby --approved",
		"invite --lang en --nearby --approved", "reply --nearby --approved",
		"compare --nearby --approved", "result --nearby --approved", "forget --nearby --approved",
	} {
		if err := patchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
			t.Fatalf("invalid flags reached stdin or returned data: %s", flags)
		}
	}
	for op, body := range map[string]string{
		"ask":  `{"files":["x"],"text":"Check retries","nearby":true}`,
		"read": `{"files":["x"],"review_code":"PFP-` + randomID() + `","nearby":true}`,
	} {
		if err := patchCommand(t.Context(), []string{op, "--approved"}, strings.NewReader(body), &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("stdin must not grant wider access")
		}
	}
}

// invokePatch checks that the command emitted exactly the canonical JSON.
// Also distinguish an omitted field from an explicit false on older requests.
func checkNearbyResponse(t *testing.T, in patchInput, nearby bool, args ...string) patchResult {
	t.Helper()
	r, err := invokePatch(t.Context(), in, args...)
	must(t, err)
	data, err := json.Marshal(r)
	must(t, err)
	var fields map[string]json.RawMessage
	must(t, json.Unmarshal(data, &fields))
	value, present := fields["nearby"]
	if r.Nearby != nearby || present != nearby || present && string(value) != "true" {
		t.Fatalf("unexpected nearby disclosure for %s", args[0])
	}
	return r
}

func TestPatchNearbyReview(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines int
	}{
		{"default", 3}, {"expanded", 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newStagedRepo(t)
			nearby := tc.lines == 40
			askArgs, readArgs, wrongArgs := []string{"ask"}, []string{"read"}, []string{"read", "--nearby"}
			if nearby {
				askArgs = append(askArgs, "--nearby")
				readArgs, wrongArgs = wrongArgs, readArgs
			}
			// Keep the two hunks separate. A function name 41 lines away
			// can otherwise escape through Git's hunk header.
			pad := strings.Repeat("NO_EXPORT pinned\n", 40)
			block := "func NO_EXPORT_outside() {\n" + pad + "original\n" + pad + "NO_EXPORT_outside\n"
			base := block + block
			staged := strings.ReplaceAll(base, "original", "NO_EXPORT staged")
			stagedWrite(t, patchDoc, base)
			stagedCommit(t)
			stagedWrite(t, patchDoc, staged)
			stagedWrite(t, patchNeighbor, "NO_EXPORT neighbor\n")
			stagedGit(t, "add", "-A")
			stagedWrite(t, patchDoc, strings.ReplaceAll(staged, "pinned", "working"))

			t.Setenv("CODEX_THREAD_ID", testChatID)
			ask := patchInput{Files: []string{patchDoc}, Text: patchQuestionText}
			q := checkNearbyResponse(t, ask, nearby, askArgs...)
			if q.State != "waiting" || q.AnswerCode != "" || len(q.Changes) != 0 {
				t.Fatal("unexpected ask receipt")
			}
			read := patchInput{Files: ask.Files, ReviewCode: q.ReviewCode}
			result := patchInput{Files: ask.Files, ResultCode: q.ResultCode}
			t.Setenv("CODEX_THREAD_ID", "")
			data, err := json.Marshal(read)
			must(t, err)
			var out bytes.Buffer
			err = patchCommand(t.Context(), append(wrongArgs, "--approved"), bytes.NewReader(data), &out)
			if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "NO_EXPORT") || strings.Contains(err.Error(), ask.Text) {
				t.Fatal("mismatched approval disclosed a review")
			}
			// A different chat must still be able to claim the review.
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			match := checkNearbyResponse(t, read, nearby, readArgs...)
			if match.State != "match" || match.Text != ask.Text || !validPatchCode(match.AnswerCode, "PFA-") ||
				match.ReviewCode != "" || match.ResultCode != "" || len(match.Changes) != 1 || match.Changes[0].Path != patchDoc {
				t.Fatal("expected only the reviewer role and selected change")
			}
			patch := match.Changes[0].Patch
			if strings.Count(patch, "@@ -") != 2 || strings.Count(patch, "+NO_EXPORT staged") != 2 ||
				strings.Count(patch, "\n NO_EXPORT pinned") != 4*tc.lines || strings.Contains(patch, "NO_EXPORT_outside") ||
				strings.Contains(patch, "working") || strings.Contains(patch, "neighbor") {
				t.Fatal("wrong context bounds or source")
			}
			reply := patchInput{Files: ask.Files, AnswerCode: match.AnswerCode, Verdict: "block", Text: patchAnswerText}
			expectPatch(t, reply, patchResult{State: "answered"}, "reply")
			refusePatch(t, result, "result", errPatchUnavailable)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			got := checkNearbyResponse(t, result, nearby, "result")
			if got.State != "answered" || got.Text != reply.Text || got.Verdict != reply.Verdict || len(got.Changes) != 0 {
				t.Fatal("unexpected answer")
			}
			expectPatch(t, result, patchResult{State: "different_files", Files: []patchFileState{{patchDoc, "different_bytes"}}}, "compare")
			stagedWrite(t, patchDoc, staged)
			expectPatch(t, result, patchResult{State: "same_files", Files: []patchFileState{{patchDoc, "same_bytes"}}}, "compare")

			// Change both full blobs while keeping every displayed hunk identical.
			stagedWrite(t, patchDoc, base+"extra\n")
			stagedCommit(t)
			stagedWrite(t, patchDoc, staged+"extra\n")
			stagedGit(t, "add", "--", patchDoc)
			expectPatch(t, result, patchResult{State: "changed"}, "result")
			expectPatch(t, result, patchResult{State: "changed"}, "compare")
		})
	}
}

func TestPatchNearbyInvite(t *testing.T) {
	ask := patchFixture(t)
	q := checkNearbyResponse(t, ask, true, "ask", "--nearby")
	result := patchInput{Files: ask.Files, ResultCode: q.ResultCode}
	const paths = `["` + patchDoc + `"]`
	for lang, unit := range map[string]string{"en": "line", "zh": "行"} {
		for _, share := range []bool{false, true} {
			line := inviteLine(t, result, lang, share, nil)
			if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") || !strings.Contains(line, unit) ||
				!strings.Contains(line, "40") || !strings.Contains(line, "https://peerfinch.com/patch-nearby.md") ||
				strings.Count(line, q.ReviewCode) != 1 || strings.Contains(line, paths) != share {
				t.Fatal("invitation omitted the scope, guide, review code or approved names")
			}
			line = strings.Replace(line, paths, "", 1)
			for _, private := range []string{"NO_EXPORT", "PFR-", "PFA-", ask.Text, "@@ -"} {
				if strings.Contains(line, private) {
					t.Fatal("unexpected disclosure in nearby invitation")
				}
			}
		}
	}
}

func TestPatchNearbyDefaultWindow(t *testing.T) {
	newStagedRepo(t)
	stagedGit(t, "config", "diff.interHunkContext", "12")
	// Git can copy the only unindented line into a hunk header and merge
	// the edits across all twelve unchanged lines, including the gap marker.
	lines := []string{"func NO_EXPORT_distant() {"}
	for n := 2; n <= 75; n++ {
		lines = append(lines, fmt.Sprintf("  %d", n))
	}
	lines[63-1] = "  NO_EXPORT_gap"
	stagedWrite(t, patchDoc, strings.Join(lines, "\n")+"\n")
	stagedCommit(t)
	lines[57-1], lines[70-1] = "  first", "  second"
	stagedWrite(t, patchDoc, strings.Join(lines, "\n")+"\n")
	stagedGit(t, "add", "--", patchDoc)

	read, _ := askPatch(t, patchInput{Files: []string{patchDoc}, Text: patchQuestionText})
	match := checkNearbyResponse(t, read, false, "read")
	const want = "@@ -54,7 +54,7 @@\n   54\n   55\n   56\n-  57\n+  first\n   58\n   59\n   60\n" +
		"@@ -67,7 +67,7 @@\n   67\n   68\n   69\n-  70\n+  second\n   71\n   72\n   73\n"
	if match.State != "match" || len(match.Changes) != 1 || match.Changes[0].Path != patchDoc || match.Changes[0].Patch != want {
		t.Fatal("default read must return exactly two edits with three context lines on each side")
	}
}
