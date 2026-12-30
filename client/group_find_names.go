package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// In older and current local copies each filename precedes its inline
// bytes. Scan one copy in bounded chunks, keeping just the small envelope.
// A negative can exclude a post. A positive or an unfamiliar layout must
// still go through the complete task, receipt and attachment checks.
type groupFileNames struct {
	scan   *bufio.Reader
	header []byte
}

func (s *groupFileNames) mayMatch(p *Profile, e groupEvent, terms findInput) bool {
	folder, id := e.primaryCopy()
	if !p.regularMessage(folder, id) {
		return false
	}
	f, err := os.Open(p.file(folder, id))
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxBody+8192 {
		return false
	}
	return s.match(io.LimitReader(f, info.Size()), terms)
}

func (s *groupFileNames) match(input io.Reader, terms findInput) bool {
	if s.scan == nil {
		s.scan = bufio.NewReaderSize(input, 32<<10)
	} else {
		s.scan.Reset(input)
	}
	const maxHeader = 128 << 10
	const marker = `,"bytes":"`
	s.header = s.header[:0]
	for {
		part, err := s.scan.ReadSlice('"')
		if len(s.header)+len(part) > maxHeader {
			return true
		}
		s.header = append(s.header, part...)
		if err == io.EOF {
			break
		}
		if err != nil && err != bufio.ErrBufferFull {
			return true
		}
		if !bytes.HasSuffix(s.header, []byte(marker)) {
			continue
		}
		// A probable hit needs the original anyway. Stop before reading
		// its payload twice, even if there are more filenames after it.
		const name = `{"name":`
		prefix := s.header[:len(s.header)-len(marker)]
		if at := bytes.LastIndex(prefix, []byte(name)); at >= 0 {
			var n string
			if json.Unmarshal(prefix[at+len(name):], &n) == nil && terms.matches(n) {
				return true
			}
		}
		// Padded base64 never includes a quotation mark.
		for {
			_, err = s.scan.ReadSlice('"')
			if err != bufio.ErrBufferFull {
				break
			}
		}
		if err != nil {
			return true
		}
		s.header = append(s.header, '"')
	}
	var entry Entry
	if json.Unmarshal(s.header, &entry) != nil {
		return true
	}
	for _, file := range entry.Message.Files {
		if terms.matches(file.Name) {
			return true
		}
	}
	check, err := json.Marshal(entry)
	return err != nil || !bytes.Equal(s.header, check)
}
