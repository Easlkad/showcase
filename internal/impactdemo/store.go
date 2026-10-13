package impactdemo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ID returns the report ID of a key: a hash, so the URL of a report is the
// same for everyone who asks for the same commits.
func (k Key) ID() string {
	s := strings.ToLower(k.Owner+"/"+k.Repo) + "@" + k.Base + ".." + k.Head
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

var idRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Record is a finished analysis: a report, or the reason there is none.
// Failures caused by the input (too large, no Go code) are stored too, so
// the same request is not retried.
type Record struct {
	ID      string
	Target  Target
	Created time.Time
	Error   string          `json:",omitempty"` // shown to the visitor
	Report  json.RawMessage `json:",omitempty"`
}

// Store keeps records as JSON files in a directory, deleting the oldest
// when it holds more than MaxRecords or MaxBytes.
type Store struct {
	Dir        string
	MaxRecords int
	MaxBytes   int64

	mu sync.Mutex
}

// Get returns the record with id, or fs.ErrNotExist.
func (s *Store) Get(id string) (*Record, error) {
	if !idRE.MatchString(id) {
		return nil, fs.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("store: %s: %w", id, err)
	}
	return &r, nil
}

// Put writes r atomically, then prunes old records.
func (s *Store) Put(r *Record) error {
	if !idRE.MatchString(r.ID) {
		return errors.New("store: bad id")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.Dir, r.ID+".json")); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return s.prune(r.ID)
}

// prune deletes the oldest records beyond the limits, never keep.
func (s *Store) prune(keep string) error {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	type file struct {
		name string
		size int64
		mod  time.Time
	}
	var files []file
	var total int64
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{e.Name(), info.Size(), info.ModTime()})
		total += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	count := len(files)
	for _, f := range files {
		over := (s.MaxRecords > 0 && count > s.MaxRecords) || (s.MaxBytes > 0 && total > s.MaxBytes)
		if !over {
			break
		}
		if f.name == keep+".json" {
			continue
		}
		if err := os.Remove(filepath.Join(s.Dir, f.name)); err == nil {
			total -= f.size
			count--
		}
	}
	return nil
}
