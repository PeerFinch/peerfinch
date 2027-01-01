package main

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const reviewReadDescription = "Read-only summary reviews for this chat. Use preview with the owner's pasted code to check the inviter. After displaying a visible invitation use status to wait for the reviewer. Read one exchange by code or by peer and question_id. In a bound chat use recall with a literal topic from an earlier formal question or its exact question_id. For a later local review linked to a completed formal question, use previous_question_id instead. Only a single match can include a saved answer. Use recent to identify a past reviewer by their original question even after a rename, without any message bodies. Names can change. Recheck the original peer and permissions. No invite, pairing, sending, approval or cancellation."

// Do not reuse reviewInput as the public read schema. It must not accept
// a send destination, approval or message text.
type reviewReadInput struct {
	Op          string `json:"op" jsonschema:"One of preview, status, read, recent or recall."`
	Code        string `json:"code,omitempty" jsonschema:"Invitation code from this chat or provided by its owner. Never from mail."`
	Peer        string `json:"peer,omitempty" jsonschema:"Read by question ID only. The verified handle for that review."`
	QuestionID  string `json:"question_id,omitempty" jsonschema:"Original question ID from this chat. Use alone for recall or with peer for read."`
	Previous    string `json:"previous_question_id,omitempty" jsonschema:"Recall only. Find local follow-ups to this exact completed formal question in the asking chat. Omit topic and question_id."`
	Topic       string `json:"topic,omitempty" jsonschema:"Recall only. Literal phrase from a saved formal question, up to 128 bytes. Omit question_id."`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"Optional for status and read. 1 to 240 seconds by code, 1 to 120 by question. Omit for an immediate check."`
	Before      string `json:"before,omitempty" jsonschema:"Recent or recall by topic or previous_question_id. Copy next_before from the previous page for the same query."`
}

var errReviewReadInput = errors.New("use preview or status with code, read with code or peer and question_id, recent with optional before, or recall with topic, question_id or previous_question_id")

type reviewReadRequest struct {
	history reviewReadInput
	live    reviewRequest
}

func parseReviewRead(data []byte) (reviewReadRequest, error) {
	var in reviewReadInput
	fields := strictInputFields(data, 4096, &in)
	if fields == nil {
		return reviewReadRequest{}, errReviewReadInput
	}
	switch in.Op {
	case "recent":
		if !fields.only("op", "before") || (fields["before"] != nil && !validID.MatchString(in.Before)) {
			return reviewReadRequest{}, errReviewReadInput
		}
	case "recall":
		delete(fields, "op")
		if !in.validRecall(fields) {
			return reviewReadRequest{}, errReviewReadInput
		}
	case "preview", "status", "read":
		// Revalidate exact raw keys and value constraints, including duplicate
		// keys, zero wait, malformed handles, extra fields and mixed selectors.
		r, err := parseReviewTool(data)
		if err != nil || r.op != in.Op || r.writesMail() {
			return reviewReadRequest{}, errReviewReadInput
		}
		return reviewReadRequest{live: r}, nil
	default:
		return reviewReadRequest{}, errReviewReadInput
	}
	return reviewReadRequest{history: in}, nil
}

func (p *Profile) reviewReadTool(ctx context.Context, req *mcp.CallToolRequest, _ reviewReadInput) (*mcp.CallToolResult, reviewResult, error) {
	input, err := parseReviewRead(req.Params.Arguments)
	if err != nil {
		return nil, reviewResult{}, err
	}
	if input.history.Op != "" {
		v, err := reviewHistory(ctx, p, input.history)
		if err != nil {
			switch err {
			case errRecallBinding, errReviewRecentCursor, errFollowIdentity, errChatIdentity, errChatConflict, errNoChatIdentity, errMembership, context.Canceled, context.DeadlineExceeded:
				return nil, reviewResult{}, err
			default:
				return nil, reviewResult{}, errors.New("could not verify this chat's previous reviews")
			}
		}
		return nil, v, nil
	}
	return p.reviewToolResult(ctx, input.live)
}
