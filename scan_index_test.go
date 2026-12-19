package main

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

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
	if _, hit := loadIndexed(db, file, codex, stat); !hit {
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
	info, err := os.Stat(file)
	if err != nil {
		b.Fatal(err)
	}
	db := openIndex(filepath.Join(root, "scan.sqlite"))
	if db == nil {
		b.Fatal("index unavailable")
	}
	defer db.Close()
	result, _ := loadIndexed(db, file, codex, info)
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
				got, hit := loadIndexed(cache, file, codex, info)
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
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, hit := loadIndexed(db, file, codex, info); hit || got == nil {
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
	if _, hit := loadIndexed(db, file, codex, info); !hit {
		t.Fatal("expected warm index")
	}
}
