package main

import (
	"github.com/klauspost/compress/zstd"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCompressedRotation(t *testing.T) {
	root := t.TempDir()
	var tracker Tracker
	scan := func(failed int) {
		t.Helper()
		report := tracker.Scan(root, root, root)
		if report.Failed != failed {
			t.Fatal(report)
		}
	}
	raw := writeLog(t, root, "sessions/2026", "example", cxLog)
	scan(0)
	filter := Filter{Agent: codex}
	want, history := tracker.GetStats(filter), tracker.GetHistory(filter, "review")
	if want.Total != 3 || len(history) != 2 || want.Ranks[0].Last.IsZero() {
		t.Fatal(want)
	}
	same := func() {
		t.Helper()
		scan(0)
		if !reflect.DeepEqual(want, tracker.GetStats(filter)) || !reflect.DeepEqual(history, tracker.GetHistory(filter, "review")) {
			t.Fatal("changed stats or history")
		}
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	packed := enc.EncodeAll([]byte(cxLog), nil)
	write := func(file string, b []byte) {
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(raw+".zst", packed)
	same()
	if err := os.Remove(raw); err != nil {
		t.Fatal(err)
	}
	same()
	same()
	archive := filepath.Join(root, "archived_sessions", "example.jsonl.zst")
	if err := os.MkdirAll(filepath.Dir(archive), 0700); err != nil {
		t.Fatal(err)
	}
	write(archive, packed)
	same()
	if err := os.Remove(raw + ".zst"); err != nil {
		t.Fatal(err)
	}
	same()
	for _, broken := range [][]byte{nil, []byte("bad frame"), packed[:len(packed)-1]} {
		write(archive, broken)
		scan(1)
		if tracker.GetStats(filter).Total != 0 || len(tracker.cache) != 0 {
			t.Fatal("cached partial data")
		}
	}
	write(archive, packed)
	same()
	write(writeLog(t, root, "projects/demo", "other", "")+".zst", []byte("ignored"))
	same()
}

func TestCompressedStreamOver128MiB(t *testing.T) {
	root := t.TempDir()
	raw := writeLog(t, root, "sessions", "large", "")
	if err := os.Remove(raw); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(raw + ".zst")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := zstd.NewWriter(file, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	pad := []byte(strings.Repeat(" ", 32768) + "\n")
	for i := 0; i < 4097; i++ {
		if _, err := enc.Write(pad); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := enc.Write([]byte(cxLog)); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	var tracker Tracker
	if report := tracker.Scan(root, root, root); report.Failed != 0 || tracker.GetStats(Filter{}).Total != 3 {
		t.Fatal(report)
	}
}

func TestReleaseNotesBoundToCheckedTag(t *testing.T) {
	u := Updater{pending: update{tag: "v2.0.0"}, notes: "改进"}
	if u.Notes("v2.0.0") != "改进" || u.Notes("v2.1.0") != "" {
		t.Fatal("wrong version")
	}
}
