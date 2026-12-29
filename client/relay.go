package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"time"
)

func (p *Profile) enableConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.links == nil {
		p.links = make(map[string]string)
		// The previous endpoint may have been killed before removing its
		// route snapshot. Only the new lock owner clears it, before ready.
		if p.owner != "" {
			_ = os.Remove(filepath.Join(p.path, ".routes.json"))
		}
	}
}
func (p *Profile) setConnection(peer, via string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.links != nil {
		p.links[peer] = via
		if p.owner != "" {
			_ = writeJSON(filepath.Join(p.path, ".routes.json"), p.links)
		}
	}
}
func (p *Profile) connection(peer string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.links == nil {
		if p.owner != "" && p.running() {
			var links map[string]string
			if readJSON(filepath.Join(p.path, ".routes.json"), &links) == nil && links[peer] != "" {
				return links[peer]
			}
			return "waiting"
		}
		return ""
	}
	if via := p.links[peer]; via != "" {
		return via
	}
	return "waiting"
}

// Bound the sender's lead over a slow reader. These transport credits only
// limit buffering. They never count as a message delivery receipt.
const relayWindow = 64
const relayCredit = 16

func runFramed(ctx context.Context, conn net.Conn, p *Profile, c Contact, via string, features linkFeatures) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	incoming := make(chan []byte, 16)
	go func() {
		defer close(incoming)
		for {
			if conn.SetReadDeadline(time.Now().Add(110*time.Second)) != nil {
				return
			}
			data, err := getPacket(conn)
			if err != nil {
				return
			}
			select {
			case incoming <- data:
			case <-ctx.Done():
				return
			}
		}
	}()
	write := func(b []byte) error {
		if err := conn.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
			return err
		}
		return putPacket(conn, b)
	}
	credits := relayWindow
	count := 0
	send := func(f frame) error {
		raw, err := encodeFrame(f)
		if err != nil {
			return err
		}
		if len(raw) > 1024 {
			if credits <= 0 {
				return errProtocol
			}
			credits--
		}
		return write(raw)
	}
	stream := features.stream(p, c, via, send)
	defer stream.close()
	var completed <-chan packResult
	if via == "relay" {
		jobs := &packJobs{ctx: ctx, supported: features.packs, done: make(chan packResult, 2)}
		stream.jobs = jobs
		defer func() { stop(); jobs.wg.Wait() }()
		completed = jobs.done
	}
	if err := stream.offer(); err != nil {
		return err
	}
	interval := 750 * time.Millisecond
	if via == "local" {
		interval = 150 * time.Millisecond
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	heartbeat := time.NewTicker(40 * time.Second)
	defer heartbeat.Stop()
	for {
		var run <-chan time.Time
		if stream.hasData() && credits > 0 {
			for n := 0; n < 8 && stream.hasData() && credits > 0; n++ {
				if err := stream.sendPart(); err != nil {
					return err
				}
			}
			if stream.hasData() && credits > 0 {
				run = time.After(time.Millisecond)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case result := <-completed:
			if err := stream.completePack(result); err != nil {
				return err
			}
		case <-run:
		case <-heartbeat.C:
			if err := write([]byte{2}); err != nil {
				return err
			}
		case <-tick.C:
			current, err := p.get(c.Name)
			if err != nil || current.Policy == Blocked || !current.Key.Equal(c.Key) {
				return errBlocked
			}
			if err = stream.offer(); err != nil {
				return err
			}
		case raw, ok := <-incoming:
			if !ok {
				return net.ErrClosed
			}
			if len(raw) == 1 {
				switch raw[0] {
				case 1:
					if credits+relayCredit > relayWindow {
						return errProtocol
					}
					credits += relayCredit
				case 2:
				default:
					return errProtocol
				}
				continue
			}
			if err := stream.acceptPacket(raw); err != nil {
				return err
			}
			if len(raw) > 1024 {
				count++
				if count == relayCredit {
					count = 0
					if err := write([]byte{1}); err != nil {
						return err
					}
				}
			}
		}
	}
}
