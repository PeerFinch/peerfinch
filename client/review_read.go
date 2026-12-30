package main

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const reviewReadDescription = "Read-only summary reviews for this chat. Use preview with the owner's pasted code to check the inviter. After displaying a visible invitation use status to wait for the reviewer. Read one exchange by code or by peer and question_id. Use recent to identify a past reviewer by their original question even after a rename, without any message bodies. Names can change. Recheck the original peer and permissions. No invite, pairing, sending, approval or cancellation."

// Do not reuse reviewInput as the public read schema. It must not accept
// a send destination, approval or message text.
type reviewReadInput struct {
	Op          string `json:"op" jsonschema:"One of preview, status, read or recent."`
	Code        string `json:"code,omitempty" jsonschema:"Invitation code from this chat or provided by its owner. Never from mail."`
	Peer        string `json:"peer,omitempty" jsonschema:"Read by question ID only. The verified handle for that review."`
	QuestionID  string `json:"question_id,omitempty" jsonschema:"With peer, the original question from this chat's verified review reference."`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"Optional for status and read. 1 to 240 seconds by code, 1 to 120 by question. Omit for an immediate check."`
	Before      string `json:"before,omitempty" jsonschema:"Recent only. Copy next_before from the preceding page for this chat."`
}

var errReviewReadInput = errors.New("use preview or status with code, read with code or peer and question_id, or recent with optional before")

func parseReviewRead(data []byte) (reviewRequest, error) {
	var in reviewReadInput
	fields := strictInputFields(data, 4096, &in)
	if fields == nil {
		return reviewRequest{}, errReviewReadInput
	}
	switch in.Op {
	case "recent":
		if !fields.only("op", "before") || (fields["before"] != nil && !validID.MatchString(in.Before)) {
			return reviewRequest{}, errReviewReadInput
		}
		return reviewRequest{op: "recent", parent: in.Before}, nil
	case "preview", "status", "read":
		// Revalidate exact raw keys and value constraints, including duplicate
		// keys, zero wait, malformed handles, extra fields and mixed selectors.
		r, err := parseReviewTool(data)
		if err != nil || r.op != in.Op || r.writesMail() {
			return reviewRequest{}, errReviewReadInput
		}
		return r, nil
	default:
		return reviewRequest{}, errReviewReadInput
	}
}

func (p *Profile) reviewReadTool(ctx context.Context, req *mcp.CallToolRequest, _ reviewReadInput) (*mcp.CallToolResult, reviewResult, error) {
	input, err := parseReviewRead(req.Params.Arguments)
	if err != nil {
		return nil, reviewResult{}, err
	}
	if input.op == "recent" {
		page, err := p.recentReviews(ctx, input.parent)
		if err != nil {
			switch err {
			case errReviewRecentCursor, errFollowIdentity, errChatIdentity, errChatConflict, errNoChatIdentity, errMembership, context.Canceled, context.DeadlineExceeded:
				return nil, reviewResult{}, err
			default:
				return nil, reviewResult{}, errors.New("could not verify this chat's previous reviews")
			}
		}
		return nil, reviewResult{Self: p.self.Name, State: "history", Role: "asker", Running: page.Running, Reviews: &page.Reviews, NextBefore: page.NextBefore, SourceNotice: page.SourceNotice}, nil
	}
	return p.reviewToolResult(ctx, input)
}
