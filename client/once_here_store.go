package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// The ordinary record digest still requires the role used by once. This
// independent checksum detects damage or a misplaced record without giving
// the read-only lookup a role. It covers the entire committed record,
// including its normal digest. Access relies on the private OS store and
// the exact original chat, just like other local discovery indexes.
func (r onceRecord) hereDigest(id string) string {
	r.HereDigest = ""
	data, _ := json.Marshal(r)
	return hash(append([]byte("PeerFinch once here v1\n"+id+"\n"), data...))
}

// Only record filenames and the original creation time. Never store a
// question, answer, session ID or role code in the index. One index per
// asking chat lets a lookup avoid listing the store or opening old mail.
type onceHereItem struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"created_at"`
}

type onceHereIndex struct {
	Owner  string         `json:"owner"`
	Items  []onceHereItem `json:"items"`
	Digest string         `json:"digest"`
}

func (i onceHereIndex) digest() string {
	i.Digest = ""
	data, _ := json.Marshal(i)
	return hash(append([]byte("PeerFinch once here index v1\n"), data...))
}

func (q onceRequest) hereIndexPath() string {
	// Keep older readers and ordinary lookups out of the two-opinion index.
	if q.two {
		return filepath.Join(q.dir, "two-here-"+q.actor+".json")
	}
	return filepath.Join(q.dir, "here-"+q.actor+".json")
}

const onceHereIndexLimit = 1 << 20

// All index operations run under the ordinary once lock.
func (q onceRequest) hereIndex() (onceHereIndex, error) {
	var index onceHereIndex
	if !validHash.MatchString(q.actor) || q.actor != onceActor() {
		return index, errOnceHereChat
	}
	err := exchangeRecord(q.hereIndexPath(), onceHereIndexLimit, &index)
	if os.IsNotExist(err) {
		return onceHereIndex{Owner: q.actor}, nil
	}
	if err != nil || index.Owner != q.actor || len(index.Items) == 0 || index.Digest != index.digest() {
		return onceHereIndex{}, errOnceStore
	}
	seen := make(map[string]bool, len(index.Items))
	for _, item := range index.Items {
		if !validHash.MatchString(item.ID) || seen[item.ID] || item.CreatedAt <= 0 {
			return onceHereIndex{}, errOnceStore
		}
		seen[item.ID] = true
	}
	return index, nil
}

// Add only on an explicitly approved ask. No reply or result can enroll
// an old question. Publish the pointer first, so interrupted creation can
// at worst leave an inert pointer. Lookup always needs the live record.
func (q onceRequest) updateHereIndex(item onceHereItem, add bool) error {
	index, err := q.hereIndex()
	if err != nil {
		return err
	}
	active := index.Items[:0]
	found := false
	for _, previous := range index.Items {
		if previous.ID == item.ID {
			if add || previous != item {
				return errOnceStore
			}
			found = true
			continue
		}
		// Expiry stops reading. Keep the existing pointer until deletion so
		// the original owner can still clean up the local plaintext.
		active = append(active, previous)
	}
	if add {
		active = append(active, item)
	} else if !found {
		return nil
	}
	if len(active) == 0 {
		if os.Remove(q.hereIndexPath()) != nil {
			return errOnceStore
		}
		return nil
	}
	index.Items = active
	index.Digest = index.digest()
	data, err := json.Marshal(index)
	if err != nil || len(data) > onceHereIndexLimit || writeJSON(q.hereIndexPath(), index) != nil {
		return errOnceStore
	}
	return nil
}
