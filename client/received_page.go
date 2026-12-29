package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
)

var (
	errReceivedCursor = errors.New("use the next_before cursor from received history for this contact")
	errReceivedLookup = errors.New("could not verify received mail for this contact")
)

// Resolve the pinned contact before reading the inbox. A blocked or replaced
// contact cannot reuse its previous handle to recover old correspondence.
func (p *Profile) receivedPin(peer string) (string, error) {
	if p.owner != "" {
		if err := p.followIdentity(); err != nil {
			return "", err
		}
	}
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return "", errReceivedLookup
	}
	if st, err := os.Lstat(filepath.Join(p.path, "inbox")); err != nil || !st.IsDir() {
		return "", errSentFolder
	}
	return hash(c.Key), nil
}

// A scan may have overlapped a change of contact or permission. Discard the
// entire result, including any cursor, if this is no longer the same pair.
func (p *Profile) confirmReceived(peer, pin string, result History) (History, error) {
	current, err := p.receivedPin(peer)
	if err != nil || current != pin {
		return History{}, errReceivedLookup
	}
	return result, nil
}

func (p *Profile) receivedHistory(peer, id string) (History, error) {
	pin, err := p.receivedPin(peer)
	if err != nil {
		return History{}, err
	}
	e, ok := p.directRecord("inbox", id, peer, pin)
	if !ok {
		return History{}, errReceivedLookup
	}
	return p.confirmReceived(peer, pin, History{
		Source: Notice, Messages: []View{p.localNames().view(p, e)},
	})
}

// Both questions and replies belong in the inbox. Page by local receipt
// time and ID, the same order used by inbox and wait. Only legacy records
// without a receipt time fall back to the sender's timestamp.
func (p *Profile) receivedPage(peer, before string, filesOnly bool) (History, error) {
	const pageSize = 20
	pin, err := p.receivedPin(peer)
	if err != nil {
		return History{}, err
	}
	var cursor mailRow
	if before != "" {
		e, ok := p.directRecord("inbox", before, peer, pin)
		if !ok || filesOnly && len(e.Message.Files) == 0 {
			return History{}, errReceivedCursor
		}
		cursor = e.mailRow("inbox")
	}
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return History{}, err
	}
	var rows []mailRow
	var buf mailBuffer
	var reader verifiedMailReader
	for _, id := range ids {
		if !p.regularMessage("inbox", id) {
			continue
		}
		e, files, ok := buf.summary(p, "inbox", id)
		if !ok || filesOnly && !files || !p.directPair(e, "inbox", id, peer, pin) {
			continue
		}
		r := e.mailRow("inbox")
		if before == "" || r.compare(cursor) < 0 {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, mailRow.compare)
	book := p.localNames()
	out := History{Source: Notice, Messages: []View{}}
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		e, ok := reader.loadRow(p, r)
		if !ok || filesOnly && len(e.Message.Files) == 0 || !p.directPair(e, "inbox", r.id, peer, pin) {
			continue
		}
		// Only a fully verified extra item establishes another page.
		if len(out.Messages) == pageSize {
			out.NextBefore = out.Messages[pageSize-1].ID
			break
		}
		v := book.view(p, e)
		if filesOnly {
			v.Text = ""
		}
		out.Messages = append(out.Messages, v)
	}
	slices.Reverse(out.Messages)
	return p.confirmReceived(peer, pin, out)
}
