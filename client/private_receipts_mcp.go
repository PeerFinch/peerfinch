package main

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type privateReceiptsInput struct {
	Since  int64  `json:"since" jsonschema:"Inclusive positive Unix milliseconds for the original assignment."`
	Before int64  `json:"before" jsonschema:"Exclusive Unix milliseconds after since. Later progress is not filtered out."`
	After  string `json:"after,omitempty" jsonschema:"Only next_after from a previous page for this same assignment window."`
}

func (p *Profile) privateReceiptsTool(ctx context.Context, req *mcp.CallToolRequest, in privateReceiptsInput) (*mcp.CallToolResult, privateReceiptsPage, error) {
	// Never infer an open-ended range, drop a malformed cursor or accept a
	// silently rounded timestamp. Check the bytes received by the server.
	var exact privateReceiptsInput
	if req == nil || req.Params == nil {
		return nil, privateReceiptsPage{}, errPrivateReceiptsUsage
	}
	fields := strictInputFields(req.Params.Arguments, 1024, &exact)
	if !fields.only("since", "before", "after") || fields["since"] == nil || fields["before"] == nil ||
		(fields["after"] != nil && exact.After == "") || in != exact {
		return nil, privateReceiptsPage{}, errPrivateReceiptsUsage
	}
	page, err := p.privateReceipts(ctx, exact.Since, exact.Before, exact.After)
	return nil, page, err
}
