package main

import (
	"path/filepath"
	"testing"
)

func TestStripeBoundariesAndCharges(t *testing.T) {
	p, err := GetProtectionPolicy("rs-3-2")
	if err != nil {
		t.Fatal(err)
	}
	file := FileRecord{OriginalSize: DefaultChunkSize + 1}
	for _, n := range []int64{DefaultChunkSize, 1} {
		for i := 0; i < p.TotalShards; i++ {
			file.Shards = append(file.Shards, ShardMeta{Index: i, StripeBytes: n})
		}
	}
	groups, err := stripes(file, p)
	if err != nil || len(groups) != 2 || groups[1].OriginalSize != 1 {
		t.Fatalf("stripe boundary: %v", err)
	}
	if got, want := protectedBytes(p, file.OriginalSize), int64(5*((DefaultChunkSize+2)/3+28+1+28)); got != want {
		t.Fatalf("cost %d want %d", got, want)
	}
	file.Shards[6].Index = 0
	if _, err := stripes(file, p); err == nil {
		t.Fatal("duplicate index accepted")
	}
	file.Shards = file.Shards[:5]
	for i := range file.Shards {
		file.Shards[i].StripeBytes = 0
	}
	if _, err := stripes(file, p); err != nil {
		t.Fatal("legacy manifest", err)
	}
}
func TestRetentionByPlacement(t *testing.T) {
	m, err := NewMetadataStore(filepath.Join(t.TempDir(), "retention.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.db.Close()
	if err = m.SaveObjectVersion(ObjectVersion{ID: "past", FileKey: "old", Version: 1, Shards: []ShardMeta{{NodeID: "a", CID: "v"}}}); err != nil {
		t.Fatal(err)
	}
	if err = m.SaveSnapshot(SnapshotRecord{ID: "snap", Name: "snap", Items: []SnapshotItem{{Key: "file", Shards: []ShardMeta{{NodeID: "b", CID: "s"}}}}}); err != nil {
		t.Fatal(err)
	}
	refs, err := m.references(true)
	if err != nil || !refs["a:v"] || !refs["b:s"] || refs["b:v"] {
		t.Fatalf("%v %v", refs, err)
	}
	if _, err = m.db.Exec("UPDATE snapshots SET manifest_json='broken'"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.references(true); err == nil {
		t.Fatal("collection must stop on unreadable snapshot")
	}
}
