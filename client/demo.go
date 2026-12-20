package main

import (
	"context"
	"encoding/json"
	"errors"

	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Helpers for the isolated two-device transport check.
// Only signaling is in-process. Bytes cross a real WebRTC data channel.
func probeClient(ctx context.Context, p *Profile) (*mcp.ClientSession, error) {
	return localClient(ctx, p, tools(p))
}
func localClient(ctx context.Context, p *Profile, server *mcp.Server) (*mcp.ClientSession, error) {
	a, b := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, a, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "probe-" + p.self.Name, Version: version}, nil).Connect(ctx, b, nil)
}
func invoke(ctx context.Context, client *mcp.ClientSession, name string, args, out any) error {
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "peerfinch_" + name, Arguments: args})
	if err != nil {
		return err
	}
	if result.IsError {
		return errors.New("MCP tool error: " + name)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func waitFor(ctx context.Context, client *mcp.ClientSession, id string) (View, error) {
	for {
		var history History
		if err := invoke(ctx, client, "history", Filter{}, &history); err != nil {
			return View{}, err
		}
		for _, v := range history.Messages {
			if v.ID == id && v.State == "delivered" {
				return v, nil
			}
		}
		select {
		case <-ctx.Done():
			return View{}, ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
}
func loopPair(ctx context.Context, a, b *Profile) (*endpoint, *endpoint, error) {
	cfg := routeConfig{local: true, mode: "direct"}
	ca, err := a.get(b.self.Name)
	if err != nil {
		return nil, nil, err
	}
	cb, err := b.get(a.self.Name)
	if err != nil {
		return nil, nil, err
	}
	x, err := newEndpoint(ctx, a, ca, cfg, nil)
	if err != nil {
		return nil, nil, err
	}
	y, err := newEndpoint(ctx, b, cb, cfg, nil)
	if err != nil {
		x.close()
		return nil, nil, err
	}
	if !x.first {
		x, y = y, x
	}
	nonce := randomID()
	for _, peers := range [][2]*endpoint{{x, y}, {y, x}} {
		s, err := peers[0].localSignal(ctx, nonce)
		if err == nil {
			err = peers[1].remoteSignal(s, nonce)
		}
		if err != nil {
			x.close()
			y.close()
			return nil, nil, err
		}
	}
	return x, y, nil
}
