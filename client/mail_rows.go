package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"strings"
)

// Listing needs the local order, not the full attachments, name resolution
// or group projection of every message ever received. A candidate only ranks
// records. Always read the original before displaying it.
type mailRow struct {
	folder, id string
	when       int64
}

func (e Entry) mailRow(folder string) mailRow {
	when := e.Message.Created
	if e.State == "received" && e.ReceivedAt > 0 {
		when = e.ReceivedAt
	}
	return mailRow{folder, e.Message.ID, when}
}

func (a mailRow) compare(b mailRow) int {
	if n := cmp.Compare(a.when, b.when); n != 0 {
		return n
	}
	return strings.Compare(a.id, b.id)
}

func (r mailRow) load(p *Profile) (Entry, bool) {
	e, ok := p.verifiedMail(r.folder, r.id)
	return e, ok && e.mailRow(r.folder) == r
}

// A projected header is only a candidate. Verify the whole saved message,
// including inline attachments, before displaying it or counting a reply.
// Read into one bounded buffer instead of repeatedly growing Decoder's copy.
func (p *Profile) verifiedMail(folder, id string) (Entry, bool) {
	if !p.regularMessage(folder, id) {
		return Entry{}, false
	}
	f, err := os.Open(p.file(folder, id))
	if err != nil {
		return Entry{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxBody+8192 {
		return Entry{}, false
	}
	data := make([]byte, info.Size())
	var e Entry
	if _, err := io.ReadFull(f, data); err != nil || json.Unmarshal(data, &e) != nil || e.Message.ID != id || validate(e.Message) != nil {
		return Entry{}, false
	}
	body, err := json.Marshal(e.Message)
	if err != nil || hash(body) != e.Digest {
		return Entry{}, false
	}
	return e, true
}

// A scan can reuse this buffer. An Entry contains no slices into the raw JSON.
type mailBuffer [4096]byte

// The canonical Entry contains one files array. Its final bracket is
// followed by the optional reply ID, digest and state. Skip over inline
// attachment bytes without treating this synthetic header as real mail.
func (buf *mailBuffer) project(f *os.File) (header []byte, skippedFiles bool) {
	// Escaped JSON may take six bytes per byte of a valid message. Grow
	// only for longer text, including when the marker spans a block.
	const maxPrefix = len(mailBuffer{}) + 6*MaxText
	head := buf[:]
	var begin int
	for have := 0; ; {
		n, err := io.ReadFull(f, head[have:])
		if err == io.ErrUnexpectedEOF || err == io.EOF {
			return head[:have+n], false
		}
		if err != nil {
			return nil, false
		}
		begin = bytes.Index(head, []byte(`,"files":[`))
		if begin >= 0 {
			break
		}
		if len(head) >= maxPrefix {
			return nil, false
		}
		have = len(head)
		head = append(head, make([]byte, min(have, maxPrefix-have))...)
	}
	var tail [256]byte
	if _, err := f.Seek(-int64(len(tail)), io.SeekEnd); err != nil {
		return nil, false
	}
	if _, err := io.ReadFull(f, tail[:]); err != nil {
		return nil, false
	}
	end := bytes.LastIndexByte(tail[:], ']')
	if end < 0 {
		return nil, false
	}
	return append(head[:begin], tail[end+1:]...), true
}

func (p *Profile) mailHeader(folder, id string) (Entry, bool) {
	e, _, ok := p.mailSummary(folder, id)
	return e, ok
}

func (p *Profile) mailSummary(folder, id string) (Entry, bool, bool) {
	var buf mailBuffer
	return buf.summary(p, folder, id)
}

func (buf *mailBuffer) summary(p *Profile, folder, id string) (row Entry, hasFiles, ok bool) {
	path := p.file(folder, id)
	f, err := os.Open(path)
	if err != nil {
		return row, false, false
	}
	data, skipped := buf.project(f)
	f.Close()
	if data == nil || json.Unmarshal(data, &row) != nil {
		// Long preambles, pretty-printed backups and older layouts use the
		// original reader. Do not retain partially decoded fields on failure.
		row, skipped = Entry{}, false
		err = readJSON(path, &row)
	}
	return row, skipped || len(row.Message.Files) != 0, err == nil && row.Message.ID == id
}
