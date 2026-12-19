package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func loadIndexed(db *sql.DB, file, agent string) (*transcript, bool) {
	var index *indexBatch
	if db != nil {
		index = &indexBatch{db: db}
		defer index.flush()
	}
	var w scanWorker
	defer w.close()
	entry, hit := w.loadLog(context.Background(), index, file, agent, nil)
	return entry.data, hit
}

func TestPersistentIndex(t *testing.T) {
	root := t.TempDir()
	file := writeLog(t, root, "sessions", "example", cxLog)
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	content := encoder.EncodeAll([]byte(cxLog), nil)
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	file += ".zst"
	if err = os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(root, "cache", "index.sqlite")
	filter := Filter{Agent: codex}
	scan := func() *Tracker {
		tr := &Tracker{indexPath: index}
		if report := tr.Scan(root, root, root); report.Failed != 0 || tr.GetStats(filter).Total != 3 {
			t.Fatal(report)
		}
		return tr
	}
	original := scan()
	db := openIndex(index)
	if db == nil {
		t.Fatal("no index")
	}
	stat, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, hit := loadIndexed(db, file, codex); !hit {
		t.Fatal("miss after restart")
	}
	db.Close()
	restarted := scan()
	if !reflect.DeepEqual(original.GetHistory(filter, "review"), restarted.GetHistory(filter, "review")) || !reflect.DeepEqual(original.GetStats(filter), restarted.GetStats(filter)) {
		t.Fatal("inconsistent warm result")
	}
	if err = os.WriteFile(file, make([]byte, len(content)), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(file, stat.ModTime(), stat.ModTime()); err != nil {
		t.Fatal(err)
	}
	broken := &Tracker{indexPath: index}
	if report := broken.Scan(root, root, root); report.Failed != 1 || broken.GetStats(filter).Total != 0 {
		t.Fatal("stale index accepted", report)
	}
	if err = os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
	scan()
	if err = os.WriteFile(index, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	scan()
}

func TestRevisionAcrossRotationAndReplacement(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HMCK_V2_ROOT", root)
	t.Setenv("HMCK_DISABLE_STATS_INDEX", "")
	tr := newTracker()
	check := func(skill string, skipped int) {
		t.Helper()
		for _, reader := range []*Tracker{tr, newTracker()} {
			got := reader.Scan(root, root, root)
			stats := reader.GetStats(Filter{})
			if got.Failed != 0 || got.Sessions != 1 || got.Skipped != skipped || stats.Total != 3 || stats.Ranks[0].Skill != skill || len(reader.GetHistory(Filter{}, skill)) != 2 {
				t.Fatal(got, stats)
			}
		}
	}
	raw := writeLog(t, root, "sessions", "active", cxLog)
	check("review", 0)
	info, err := os.Stat(raw)
	if err != nil {
		t.Fatal(err)
	}
	replace := func(skill string, atomic bool) {
		t.Helper()
		file := raw
		if atomic {
			file += ".tmp"
		}
		data := strings.ReplaceAll(cxLog, "review", skill)
		if len(data) != len(cxLog) {
			t.Fatal("fixture must preserve size")
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		if atomic {
			if err := os.Rename(file, raw); err != nil {
				t.Fatal(err)
			}
		}
		check(skill, 0)
	}
	replace("update", false)
	replace("sample", true)
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	packed := encoder.EncodeAll([]byte(cxLog), nil)
	if err := os.WriteFile(raw+".zst", packed, 0600); err != nil {
		t.Fatal(err)
	}
	check("sample", 0)
	for i, body := range []string{"", "{"} {
		if err := os.WriteFile(raw, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		check("review", i)
	}
	if err := os.Remove(raw); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "archived_sessions", "active.jsonl.zst")
	if err := os.MkdirAll(filepath.Dir(archive), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(raw+".zst", archive); err != nil {
		t.Fatal(err)
	}
	check("review", 0)
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if got := tr.Scan(root, root, root); got.Sessions != 0 || tr.GetStats(Filter{}).Total != 0 {
		t.Fatal("deleted log survived")
	}
}

func TestCancelledScanKeepsPublishedSnapshot(t *testing.T) {
	root := t.TempDir()
	tr := &Tracker{}
	file := writeLog(t, root, "sessions", "example", cxLog)
	tr.Scan(root, root, root)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !tr.scan(ctx, root, root, root).Cancelled || tr.GetStats(Filter{}).Total != 3 || len(tr.cache) != 1 {
		t.Fatal("cancel replaced published results")
	}
	if tr.Scan(root, root, root).Cancelled || tr.GetStats(Filter{}).Total != 0 {
		t.Fatal("cancel affected next scan")
	}
}

func TestIndexBatchRefresh(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HMCK_V2_ROOT", root)
	t.Setenv("HMCK_DISABLE_STATS_INDEX", "")
	const count = 207
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("log-%03d", i)
		data := strings.NewReplacer(`"id":"s"`, `"id":"`+name+`"`, `"turn_id":"`, `"turn_id":"`+name, `"call_id":"`, `"call_id":"`+name).Replace(cxLog)
		writeLog(t, root, "sessions", name, data)
	}
	for i := 0; i < 2; i++ {
		tr := newTracker()
		r := tr.Scan(root, root, root)
		if r.Failed != 0 || r.Sessions != count || tr.GetStats(Filter{}).Total != count*3 {
			t.Fatal(r)
		}
		db := openIndex(tr.indexPath)
		if db == nil {
			t.Fatal("index unavailable")
		}
		var n int
		err := db.QueryRow("SELECT count(*) FROM scans").Scan(&n)
		db.Close()
		if err != nil || n != count {
			t.Fatal(n, err)
		}
	}
}

func BenchmarkLogIndex(b *testing.B) {
	root := b.TempDir()
	file := filepath.Join(root, "sample.jsonl.zst")
	line := `{"type":"other","data":"` + strings.Repeat("x", 128) + `"}` + "\n"
	plain := []byte(strings.Repeat(line, 100000) + cxLog)
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		b.Fatal(err)
	}
	compressed := encoder.EncodeAll(plain, nil)
	encoder.Close()
	if err := os.WriteFile(file, compressed, 0600); err != nil {
		b.Fatal(err)
	}
	db := openIndex(filepath.Join(root, "scan.sqlite"))
	if db == nil {
		b.Fatal("index unavailable")
	}
	defer db.Close()
	result, _ := loadIndexed(db, file, codex)
	if result == nil || len(result.usages) == 0 {
		b.Fatal("invalid fixture")
	}
	for _, mode := range []string{"parse", "warm"} {
		b.Run(mode, func(b *testing.B) {
			cache := db
			if mode == "parse" {
				cache = nil
			}
			for b.Loop() {
				got, hit := loadIndexed(cache, file, codex)
				if got == nil || hit != (mode == "warm") || len(got.usages) != len(result.usages) {
					b.Fatal("unexpected result")
				}
			}
		})
	}
}

func TestIndexDigestFollowsRawInput(t *testing.T) {
	root := t.TempDir()
	data := []byte(strings.Repeat("{}\n", 50000) + cxLog)
	file := writeLog(t, root, "sessions", "plain", string(data))
	db := openIndex(filepath.Join(root, "test.sqlite"))
	if db == nil {
		t.Fatal("index")
	}
	defer db.Close()
	if got, hit := loadIndexed(db, file, codex); hit || got == nil {
		t.Fatal("expected fresh parse")
	}
	var digest []byte
	if err := db.QueryRow("SELECT digest FROM scans").Scan(&digest); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(data)
	if !reflect.DeepEqual(digest, want[:]) {
		t.Fatal("digest mismatch")
	}
	if _, hit := loadIndexed(db, file, codex); !hit {
		t.Fatal("expected warm index")
	}
}
