package main

import (
	"bytes"
	"cmp"
	"encoding/base64"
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
	var reader verifiedMailReader
	return reader.loadRow(p, r)
}

func (reader *verifiedMailReader) loadRow(p *Profile, r mailRow) (Entry, bool) {
	e, ok := reader.read(p, r.folder, r.id)
	return e, ok && e.mailRow(r.folder) == r
}

// A projected header is only a candidate. Verify the whole saved message,
// including inline attachments, before displaying it or counting a reply.
// Read into one bounded buffer instead of repeatedly growing Decoder's copy.
func (p *Profile) verifiedMail(folder, id string) (Entry, bool) {
	var reader verifiedMailReader
	return reader.read(p, folder, id)
}

// One reader per scan, never shared or cached. Inline attachment bytes
// belong to the reader and are valid until its next read.
type verifiedMailReader struct {
	raw, decoded []byte
}

func (r *verifiedMailReader) read(p *Profile, folder, id string) (Entry, bool) {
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
	if int64(cap(r.raw)) < info.Size() {
		r.raw = make([]byte, info.Size())
	}
	data := r.raw[:info.Size()]
	if _, err := io.ReadFull(f, data); err != nil {
		return Entry{}, false
	}
	e, body, fast := r.canonicalInlineMail(data)
	if !fast && json.Unmarshal(data, &e) != nil {
		return Entry{}, false
	}
	if e.Message.ID != id || validate(e.Message) != nil {
		return Entry{}, false
	}
	if body == nil {
		body, err = json.Marshal(e.Message)
	}
	if err != nil || hash(body) != e.Digest {
		return Entry{}, false
	}
	return e, true
}

// The local writer uses encoding/json and standard padded base64. Let the
// standard decoders handle each directly, avoiding several JSON scans of
// long base64 strings. A marker is only a candidate: after replacing the
// payloads with empty strings the entire envelope must round-trip exactly.
func (r *verifiedMailReader) canonicalInlineMail(data []byte) (Entry, []byte, bool) {
	const marker = `,"bytes":"`
	const maxHeader = 128 << 10
	if len(data) < maxHeader {
		return Entry{}, nil, false
	}
	var encoded [4][]byte
	var small []byte
	n := 0
	rest := data
	for {
		at := bytes.Index(rest, []byte(marker))
		if at < 0 {
			break
		}
		at += len(marker)
		if n == len(encoded) || len(small)+at > maxHeader {
			return Entry{}, nil, false
		}
		small = append(small, rest[:at]...)
		rest = rest[at:]
		end := bytes.IndexByte(rest, '"')
		if end < 0 || end%4 != 0 {
			return Entry{}, nil, false
		}
		encoded[n] = rest[:end]
		n++
		rest = rest[end:]
	}
	if n == 0 || len(small)+len(rest) > maxHeader {
		return Entry{}, nil, false
	}
	small = append(small, rest...)
	var e Entry
	if json.Unmarshal(small, &e) != nil || len(e.Message.Files) != n {
		return Entry{}, nil, false
	}
	check, err := json.Marshal(e)
	if err != nil || !bytes.Equal(small, check) {
		return Entry{}, nil, false
	}
	// Only attachment strings have been shortened. Their full bytes
	// are inside this single message; metadata before and after is unchanged.
	msg, err := json.Marshal(e.Message)
	start := bytes.Index(small, msg)
	if err != nil || start < 0 {
		return Entry{}, nil, false
	}
	body := data[start : start+len(msg)+len(data)-len(small)]
	strict := base64.StdEncoding.Strict()
	need := strict.DecodedLen(len(data) - len(small))
	if cap(r.decoded) < need {
		r.decoded = make([]byte, need)
	}
	left := r.decoded[:need]
	for i, src := range encoded[:n] {
		// Strict decoding still permits line breaks; JSON strings do not.
		if e.Message.Files[i].Bytes == nil || len(e.Message.Files[i].Bytes) != 0 || bytes.IndexByte(src, '\n') >= 0 || bytes.IndexByte(src, '\r') >= 0 {
			return Entry{}, nil, false
		}
		size, err := strict.Decode(left, src)
		if err != nil {
			return Entry{}, nil, false
		}
		e.Message.Files[i].Bytes = left[:size:size]
		left = left[size:]
	}
	return e, body, true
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
