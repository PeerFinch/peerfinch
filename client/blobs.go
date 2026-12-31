package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	hashio "hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	decimalGB      int64 = 1_000_000_000
	maxStreamBytes int64 = 300 * decimalGB
	binaryChunk          = 16*1024 - 1
	blockSize            = 1 << 20
)

var (
	errQuota  = errors.New("insufficient large file storage, check peerfinch storage DIR")
	errStream = errors.New("attachment requires streaming")
)

type storagePolicy struct {
	Bytes int64 `json:"bytes"`
}
type blobNote struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Metered   bool   `json:"metered,omitempty"`
}

func (m Message) streamed() bool { return len(m.Files) > 0 && m.Files[0].SHA256 != "" }
func (p *Profile) blobPath(direction, id string) string {
	return filepath.Join(p.path, "blobs", direction+"-"+id+".bin")
}
func (p *Profile) notePath(direction, id string) string {
	return p.file("blobs", direction+"-"+id)
}
func (p *Profile) indexPath(id string) string {
	return filepath.Join(p.path, "blobs", "out-"+id+".blocks")
}
func (p *Profile) storageLimit() int64 {
	var cfg storagePolicy
	if readJSON(filepath.Join(p.path, "storage.json"), &cfg) != nil || cfg.Bytes < 0 || cfg.Bytes > maxStreamBytes {
		return 0
	}
	return cfg.Bytes
}
func (p *Profile) storageCommand(args []string, w io.Writer) error {
	if len(args) > 1 {
		return errors.New("usage: peerfinch storage DIR [0-300|prune]")
	}
	if len(args) == 1 && args[0] == "prune" {
		if err := p.pruneOutgoing(); err != nil {
			return err
		}
	} else if len(args) == 1 {
		size, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || size < 0 || size > 300 {
			return errors.New("choose a large-file budget in whole GB, 0 to 300")
		}
		if err := writeJSON(filepath.Join(p.path, "storage.json"), storagePolicy{size * decimalGB}); err != nil {
			return err
		}
	}
	used, err := p.reserved()
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(map[string]int64{"budget_bytes": p.storageLimit(), "reserved_bytes": used, "inline_limit_bytes": MaxFileBytes})
}

const endpointLockFile = ".peerfinch.lock"

// Only one receiver can own a profile's partial writes at a time. Closing
// the file or exiting the process releases the OS lock even after a crash.
func (p *Profile) endpointLock() (*os.File, error) {
	return p.profileLock(endpointLockFile)
}

// A status read needs no write access. Shared probes see the exclusive
// writer, never another reader. Only the actual owner creates the file.
func (p *Profile) lockHeld(filename string) (bool, error) {
	return p.probeLock(filename, os.O_RDONLY, true)
}

func (p *Profile) probeLock(filename string, flags int, allowMissing bool) (bool, error) {
	path := filepath.Join(p.path, filename)
	st, err := os.Lstat(path)
	if allowMissing && os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return false, errBlocked
	}
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(st, opened) {
		return false, errBlocked
	}
	return probeHolder(f)
}

func exclusiveHolder(f *os.File) bool {
	held, _ := probeHolder(f)
	return held
}

func (p *Profile) profileLock(filename string) (*os.File, error) {
	return p.openProfileLock(filename, os.O_RDWR|os.O_CREATE)
}

func (p *Profile) openProfileLock(filename string, flags int) (*os.File, error) {
	path := filepath.Join(p.path, filename)
	if s, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !s.Mode().IsRegular()) {
		return nil, errBlocked
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockEndpoint(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (p *Profile) pruneOutgoing() error {
	lock, err := p.endpointLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	if _, err := p.reserved(); err != nil {
		return err
	}
	notes, err := os.ReadDir(filepath.Join(p.path, "blobs"))
	if err != nil {
		return err
	}
	for _, node := range notes {
		if !strings.HasPrefix(node.Name(), "out-") || !strings.HasSuffix(node.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(node.Name(), "out-"), ".json")
		if !validID.MatchString(id) {
			return errProtocol
		}
		var msg Entry
		e := readJSON(p.file("sent", id), &msg)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil && !(msg.Message.ID == id && msg.Message.streamed() &&
			(msg.State == "delivered" || msg.State == "refused" || p.isCancelled(id))) {
			continue
		}
		if _, err = os.Stat(p.file("outbox", id)); !os.IsNotExist(err) {
			continue
		}
		p.discardBlob("out", id)
		if _, err = os.Lstat(p.notePath("out", id)); !os.IsNotExist(err) {
			return errors.New("cannot clean up a finished snapshot")
		}
	}
	return nil
}
func (p *Profile) reserved() (int64, error) {
	dir := filepath.Join(p.path, "blobs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return 0, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return 0, errQuota
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var b blobNote
		if !e.Type().IsRegular() || readJSON(filepath.Join(dir, e.Name()), &b) != nil ||
			!validID.MatchString(b.ID) || (b.Direction != "in" && b.Direction != "out") ||
			b.Direction+"-"+b.ID+".json" != e.Name() || b.Size <= 0 || b.Size > maxStreamBytes || total > maxStreamBytes-b.Size {
			return 0, errQuota
		}
		total += b.Size
	}
	return total, nil
}

// Reserve the full logical size before opening a partial file. No remote
// filename ever becomes a path, and received bytes are never executable.
func (p *Profile) reserveBlob(b blobNote) (bool, error) {
	cap := p.storageLimit()
	if b.Size <= 0 || b.Size > cap || !validID.MatchString(b.ID) {
		return false, errQuota
	}
	used, err := p.reserved()
	if err != nil {
		return false, err
	}
	var note blobNote
	path := p.notePath(b.Direction, b.ID)
	err = readJSON(path, &note)
	if err == nil {
		if note != b || b.Direction != "in" || used > cap {
			return false, errQuota
		}
		return true, nil
	}
	if !os.IsNotExist(err) || used > cap-b.Size {
		return false, errQuota
	}
	return false, writeJSON(path, b)
}
func (p *Profile) discardBlob(direction, id string) {
	if !validID.MatchString(id) {
		return
	}
	if err := os.Remove(p.blobPath(direction, id)); err == nil || os.IsNotExist(err) {
		if direction == "out" {
			if e := os.Remove(p.indexPath(id)); e != nil && !os.IsNotExist(e) {
				return
			}
		}
		_ = os.Remove(p.notePath(direction, id))
	}
}

// The outgoing message commits to a private table of fixed-size block hashes.
// Check each block before any of it leaves the machine. Reading from the same
// verified buffer also protects against changes between verification and send.
type blockTable struct {
	h     hashio.Hash
	used  int
	index []byte
}

// Large disk images may have long runs of zeros. Preserve holes when
// appending to a new regular file. All logical bytes still cross the data
// channel, count against the quota and participate in both digest checks.
// Until the final truncate a crash can lose a trailing hole. A restart
// simply retransmits those zeros starting at the last durable file length.
var zeroBlock [64 << 10]byte

type spoolWriter struct{ *os.File }

func (s spoolWriter) Write(data []byte) (int, error) {
	if runtime.GOOS != "windows" && len(data) >= 4096 && len(data) <= len(zeroBlock) && bytes.Equal(data, zeroBlock[:len(data)]) {
		if _, err := s.Seek(int64(len(data)), io.SeekCurrent); err != nil {
			return 0, err
		}
		return len(data), nil
	}
	return s.File.Write(data)
}

func (b *blockTable) flush() {
	if b.used == 0 {
		return
	}
	b.index = b.h.Sum(b.index)
	b.used = 0
	b.h.Reset()
}
func (b *blockTable) Write(p []byte) (int, error) {
	count := len(p)
	for len(p) > 0 {
		n := min(len(p), blockSize-b.used)
		_, _ = b.h.Write(p[:n])
		p = p[n:]
		b.used += n
		if b.used == blockSize {
			b.flush()
		}
	}
	return count, nil
}
func (p *Profile) readIndex(m Message) ([]byte, error) {
	f, err := os.Open(p.indexPath(m.ID))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size := ((originalBytes(m) + blockSize - 1) / blockSize) * sha256.Size
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size || size < 1 || size > 10<<20 {
		return nil, errProtocol
	}
	table, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil || int64(len(table)) != size || hash(table) != m.Files[0].Blocks {
		return nil, errProtocol
	}
	return table, nil
}

func (p *Profile) streamSnapshot(id string, files []string) ([]Attachment, error) {
	items, err := parseShareItems(files)
	if err != nil || len(items) == 0 {
		return nil, errProtocol
	}
	path := filepath.Join(p.path, "share")
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return nil, errBlocked
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	now, err := root.Stat(".")
	if err != nil || !os.SameFile(st, now) {
		return nil, errBlocked
	}
	var size int64
	var info []os.FileInfo
	for _, item := range items {
		s, err := root.Lstat(item.local)
		if err != nil || !s.Mode().IsRegular() || s.Size() < 0 || s.Size() > maxStreamBytes-size {
			return nil, errQuota
		}
		size += s.Size()
		info = append(info, s)
	}
	if size <= MaxFileBytes {
		return nil, errProtocol
	}
	if _, err := p.reserveBlob(blobNote{ID: id, Direction: "out", Size: size}); err != nil {
		return nil, err
	}
	dst, err := os.OpenFile(p.blobPath("out", id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = os.Remove(p.notePath("out", id))
		return nil, err
	}
	done := false
	defer func() {
		_ = dst.Close()
		if !done {
			p.discardBlob("out", id)
		}
	}()
	ret := make([]Attachment, 0, len(files))
	table := &blockTable{h: sha256.New()}
	for i, item := range items {
		src, err := root.Open(item.local)
		if err != nil {
			return nil, err
		}
		current, err := src.Stat()
		if err != nil || !os.SameFile(info[i], current) || current.Size() != info[i].Size() {
			_ = src.Close()
			return nil, errBlocked
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(spoolWriter{dst}, h, table), io.LimitReader(src, current.Size()+1))
		after, statErr := src.Stat()
		closeErr := src.Close()
		if copyErr != nil || statErr != nil || closeErr != nil || after.Size() != n || n != current.Size() || !after.ModTime().Equal(current.ModTime()) {
			return nil, errors.New("file changed while making private snapshot or disk is full")
		}
		sum := hex.EncodeToString(h.Sum(nil))
		if item.digest != "" && item.digest != sum {
			return nil, errFileVersion
		}
		ret = append(ret, Attachment{Name: item.base, Size: n, SHA256: sum})
	}
	if err := dst.Truncate(size); err != nil {
		return nil, err
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if err := dst.Close(); err != nil {
		return nil, err
	}
	table.flush()
	ret[0].Blocks = hash(table.index)
	index, err := os.OpenFile(p.indexPath(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if _, err = index.Write(table.index); err == nil {
		err = index.Sync()
	}
	ce := index.Close()
	if err != nil {
		return nil, err
	}
	if ce != nil {
		return nil, ce
	}
	done = true
	return ret, nil
}

func (p *Profile) openSnapshot(dir string, m Message) (*os.File, error) {
	path := p.blobPath(dir, m.ID)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != originalBytes(m) {
		return nil, errProtocol
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	s, err := f.Stat()
	if err != nil || !os.SameFile(st, s) {
		_ = f.Close()
		return nil, errProtocol
	}
	return f, nil
}

func (p *Profile) exportStream(m Message, name, target string) error {
	src, err := p.openSnapshot("in", m)
	if err != nil {
		return err
	}
	defer src.Close()
	var offset int64
	for _, a := range m.Files {
		if a.Name == name {
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			h := sha256.New()
			n, err := io.Copy(io.MultiWriter(spoolWriter{out}, h), io.NewSectionReader(src, offset, a.Size))
			if err == nil && n == a.Size {
				err = out.Truncate(n)
			}
			if err == nil {
				err = out.Sync()
			}
			closeErr := out.Close()
			if err != nil || closeErr != nil || n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
				_ = os.Remove(target)
				return errors.New("export incomplete or corrupt")
			}
			return nil
		}
		offset += a.Size
	}
	return errors.New("attachment not found")
}

func parseEnvelope(body []byte, f frame, from, to string) (Message, error) {
	var m Message
	if hash(body) != f.Digest || json.Unmarshal(body, &m) != nil || validate(m) != nil || m.ID != f.ID || m.From != from || m.To != to {
		return Message{}, errProtocol
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(canonical, body) {
		return Message{}, errProtocol
	}
	return m, nil
}

type fileTransfer struct {
	file            *os.File
	message         Message
	size, offset    int64
	table, verified []byte
}

func (s *fileTransfer) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
	*s = fileTransfer{}
}
func (t *transfer) close()        { t.txFile.close(); t.rxFile.close() }
func (t *transfer) hasData() bool { return t.body != nil || t.txFile.file != nil }
func (t *transfer) metered() bool { return t.packID != "" }

func (t *transfer) openPartial(m Message, f frame) (int64, error) {
	t.p.mu.Lock()
	defer t.p.mu.Unlock()
	expected := blobNote{ID: m.ID, Direction: "in", Size: originalBytes(m), Digest: f.Digest, Metered: t.metered()}
	// Never mix paid relay bytes with direct bytes. If a transfer restarts on
	// another route, abandon the partial copy and authorize the new attempt.
	var prior blobNote
	if readJSON(t.p.notePath("in", m.ID), &prior) == nil && prior.Digest == expected.Digest && prior.Metered != expected.Metered {
		t.p.discardBlob("in", m.ID)
	}
	resume, err := t.p.reserveBlob(expected)
	if err != nil {
		return 0, err
	}
	path := t.p.blobPath("in", m.ID)
	flags := os.O_RDWR | os.O_CREATE | os.O_EXCL
	var st os.FileInfo
	if resume {
		st, err = os.Lstat(path)
		if err == nil {
			if !st.Mode().IsRegular() || st.Size() > expected.Size {
				return 0, errProtocol
			}
			flags = os.O_RDWR
		} else if !os.IsNotExist(err) {
			return 0, err
		}
	}
	fp, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return 0, err
	}
	opened, err := fp.Stat()
	if err != nil || !opened.Mode().IsRegular() || st != nil && !os.SameFile(st, opened) {
		_ = fp.Close()
		return 0, errProtocol
	}
	offset, err := fp.Seek(0, io.SeekEnd)
	if err != nil || offset > expected.Size {
		_ = fp.Close()
		return 0, errProtocol
	}
	t.rxFile = fileTransfer{file: fp, message: m, size: expected.Size, offset: offset}
	return offset, nil
}

func (t *transfer) manifest(f frame) error {
	if !t.incoming.same(f) || t.incoming.Type != "offer" || t.permit(f, "in") != nil {
		return errProtocol
	}
	m, err := parseEnvelope(t.recv.Bytes(), f, t.peer.Name, t.p.self.Name)
	t.recv = bytes.Buffer{}
	if err != nil || !m.streamed() || !t.supportsMessage(m) {
		return errProtocol
	}
	offset, err := t.openPartial(m, f)
	if err != nil {
		t.incoming = frame{}
		return t.send(f.as("capacity"))
	}
	t.incoming = f
	res := f.as("resume")
	res.Offset = offset
	return t.send(res)
}
func (t *transfer) resume(f frame) error {
	if !t.outgoing.same(f) || t.outgoing.Type != "manifest" || !t.hold.streamed() || t.permit(f, "out") != nil {
		return errProtocol
	}
	size := originalBytes(t.hold)
	if f.Offset < 0 || f.Offset > size {
		return errProtocol
	}
	src, err := t.p.openSnapshot("out", t.hold)
	if err != nil {
		return err
	}
	table, err := t.p.readIndex(t.hold)
	if err != nil {
		_ = src.Close()
		return err
	}
	t.txFile = fileTransfer{file: src, message: t.hold, size: size, offset: f.Offset, table: table}
	t.outgoing = f
	return nil
}
func (t *transfer) sendBinary() error {
	s := &t.txFile
	if s.offset == s.size {
		s.close()
		t.deadline = time.Now().Add(time.Hour)
		return t.sendFinish()
	}
	if len(s.verified) == 0 {
		first := (s.offset / blockSize) * blockSize
		block := make([]byte, min(int64(blockSize), s.size-first))
		if _, err := s.file.ReadAt(block, first); err != nil {
			return err
		}
		start := first / blockSize * sha256.Size
		expected := sha256.Sum256(block)
		if start+sha256.Size > int64(len(s.table)) || !bytes.Equal(s.table[start:start+sha256.Size], expected[:]) {
			return errors.New("private snapshot changed before delivery")
		}
		s.verified = block[s.offset-first:]
	}
	n := min(binaryChunk, len(s.verified))
	if t.via == "relay" || t.via == "prepaid" {
		// Keep the two-byte length prefix inside one TLS plaintext record.
		n = min(n, binaryChunk-2)
	}
	buf := s.verified[:n:n]
	s.verified = s.verified[n:]
	s.offset += int64(len(buf))
	t.deadline = time.Now().Add(2 * time.Minute)
	packet := t.outgoing.as("binary")
	packet.Data = buf
	return t.send(packet)
}
func (t *transfer) receiveBinary(data []byte) error {
	s := &t.rxFile
	if s.file == nil || len(data) == 0 || len(data) > binaryChunk || s.size-s.offset < int64(len(data)) || t.permit(t.incoming, "in") != nil {
		return errProtocol
	}
	n, err := (spoolWriter{s.file}).Write(data)
	if err != nil || n != len(data) {
		return errors.New("incomplete spool write")
	}
	s.offset += int64(n)
	return nil
}
func (t *transfer) verifyStream(f frame) (Message, error) {
	s := &t.rxFile
	defer s.close()
	if s.file == nil || s.offset != s.size {
		return Message{}, errProtocol
	}
	if err := s.file.Truncate(s.size); err != nil {
		return Message{}, err
	}
	if err := s.file.Sync(); err != nil {
		return Message{}, err
	}
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return Message{}, err
	}
	for _, a := range s.message.Files {
		h := sha256.New()
		n, err := io.CopyN(h, s.file, a.Size)
		if err != nil || n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
			s.close()
			t.p.discardBlob("in", f.ID)
			return Message{}, fmt.Errorf("attachment integrity check failed")
		}
	}
	if err := t.permit(f, "in"); err != nil {
		return Message{}, err
	}
	return s.message, nil
}
