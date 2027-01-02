package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPrivateReceiptsToolOriginalWindow(t *testing.T) {
	a, b, root := receiptOrderPair(t, false)
	a.enter(t)
	ctx := t.Context()
	server, client := mcp.NewInMemoryTransports()
	ss, err := tools(a.Profile).Connect(ctx, server, nil)
	must(t, err)
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "receipts", Version: "1"}, nil).Connect(ctx, client, nil)
	must(t, err)
	defer cs.Close()

	const name = "peerfinch_task_receipts"
	list, err := cs.ListTools(ctx, nil)
	must(t, err)
	found := false
	for _, tool := range list.Tools {
		if tool.Name != name {
			continue
		}
		input, e := json.Marshal(tool.InputSchema)
		must(t, e)
		output, e := json.Marshal(tool.OutputSchema)
		must(t, e)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !bytes.Contains(input, []byte(`"after"`)) ||
			!bytes.Contains(output, []byte(`"brief_delivered"`)) || !bytes.Contains(output, []byte(`"assigned_at"`)) ||
			!bytes.Contains(output, []byte(`"task_id"`)) || bytes.Contains(output, []byte(`"evidence"`)) {
			t.Fatal("Unexpected task receipts schema", string(output))
		}
		found = true
	}
	if !found {
		t.Fatal("private receipts not available")
	}
	end := time.Now().UnixMilli() + 1000
	window := map[string]any{"since": 1, "before": end}
	expected, e := a.privateReceipts(ctx, 1, end, "")
	must(t, e)
	buf, e := json.Marshal(expected)
	must(t, e)
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: window})
	must(t, err)
	if res.IsError {
		t.Fatal("in-memory read failed", res.Content)
	}
	got, err := json.Marshal(res.StructuredContent)
	must(t, err)
	var fields map[string]any
	must(t, json.Unmarshal(buf, &fields))
	canonical, e := json.Marshal(fields)
	must(t, e)
	if len(expected.Receipts) != 1 || expected.Receipts[0].TaskID != root.TaskID || !bytes.Equal(canonical, got) ||
		bytes.Contains(got, []byte("Check the date")) || bytes.Contains(got, []byte(a.thread)) {
		t.Fatal("Unexpected assignment window", string(got))
	}
	for _, body := range []map[string]any{
		{}, {"since": 1}, {"before": end}, {"since": end, "before": end}, {"since": 0, "before": end},
		{"since": 1, "before": end, "after": ""}, {"since": 1, "before": end, "after": "invalid"},
		{"since": 1, "before": end, "after": nil}, {"since": 1, "before": end, "text": "not a receipt"},
		{"since": 1, "before": end, "approve": true}, {"since": 1, "before": end, "peer": "wang"},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: body})
		if err == nil && (!res.IsError || res.StructuredContent != nil) {
			t.Fatal("Invalid request returned data", body)
		}
	}
	b.enter(t)
	other, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: window})
	if e == nil && (!other.IsError || other.StructuredContent != nil) {
		t.Fatal("server retained access after switching chats")
	}
}

func TestPrivateReceiptsToolStrictBytes(t *testing.T) {
	for _, raw := range []string{
		`{"since":1,"since":1,"before":2}`,
		`{"since":1,"before":2,"After":"ignored"}`,
		`{"since":1,"before":2,"after":null}`,
		`{"since":1,"before":2,"after":""}`,
		`{"since":1e0,"before":2}`,
		`{"since":1,"before":2.0}`,
		`{"since":1,"before":3}`,
		`{"since":1,"before":2} {}`,
		strings.Repeat(" ", 1024) + `{"since":1,"before":2}`,
	} {
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: []byte(raw)}}
		_, page, err := (*Profile)(nil).privateReceiptsTool(t.Context(), req, privateReceiptsInput{Since: 1, Before: 2})
		if err != errPrivateReceiptsUsage || page.Receipts != nil {
			t.Fatal("raw field mismatch")
		}
	}
}
