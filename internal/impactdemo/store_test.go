package impactdemo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStore(t *testing.T) {
	s := &Store{Dir: t.TempDir(), MaxRecords: 3}
	if _, err := s.Get("0123456789abcdef"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing record: %v", err)
	}
	for _, id := range []string{"../../etc/passwd", "ABCDEF0123456789", "short"} {
		if _, err := s.Get(id); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Get(%q): %v", id, err)
		}
	}

	var ids []string
	for i := range 5 {
		k := Key{Owner: "o", Repo: "r", Base: sha('a'), Head: sha(byte('0' + i))}
		rec := &Record{ID: k.ID(), Target: Target{Key: k}, Created: time.Now(), Report: []byte(`{"schemaVersion":1}`)}
		if err := s.Put(rec); err != nil {
			t.Fatal(err)
		}
		// Distinct modification times, so pruning order is defined.
		old := time.Now().Add(time.Duration(i-10) * time.Minute)
		os.Chtimes(filepath.Join(s.Dir, rec.ID+".json"), old, old)
		ids = append(ids, rec.ID)
	}
	for i, id := range ids {
		_, err := s.Get(id)
		if i < 2 && err == nil {
			t.Errorf("record %d should have been pruned", i)
		}
		if i >= 2 && err != nil {
			t.Errorf("record %d: %v", i, err)
		}
	}
}

func TestKeyID(t *testing.T) {
	a := Key{Owner: "Miniflux", Repo: "V2", Base: sha('a'), Head: sha('b')}
	b := Key{Owner: "miniflux", Repo: "v2", Base: sha('a'), Head: sha('b')}
	if a.ID() != b.ID() || !idRE.MatchString(a.ID()) {
		t.Errorf("IDs %q and %q", a.ID(), b.ID())
	}
	c := b
	c.Head = sha('c')
	if c.ID() == b.ID() {
		t.Error("different commits must give different IDs")
	}
}

func sha(c byte) string {
	b := make([]byte, 40)
	for i := range b {
		b[i] = c
	}
	return string(b)
}
