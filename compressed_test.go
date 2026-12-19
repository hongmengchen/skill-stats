package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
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

type failedLogReader struct{}

func (failedLogReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestScanWorkerRejectsPartialReadsAndRecovers(t *testing.T) {
	var w scanWorker
	defer w.close()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	for _, pad := range []int{0, 64 << 10, 256 << 10} {
		body := strings.ReplaceAll(cxLog, "\n", "\r\n") + strings.Repeat(" ", pad) + "{}"
		broken := io.MultiReader(strings.NewReader(body), failedLogReader{})
		if data, err := w.parseFile(context.Background(), broken, "test.jsonl", codex, int64(len(body))); err != io.ErrUnexpectedEOF || data != nil {
			t.Fatal("accepted failed final read", err)
		}
		packed := enc.EncodeAll([]byte(body), nil)
		for _, input := range [][]byte{packed, packed[:len(packed)-1], packed} {
			data, err := w.parseFile(context.Background(), bytes.NewReader(input), "test.jsonl.zst", codex, int64(len(input)))
			if len(input) != len(packed) {
				if err == nil || data != nil {
					t.Fatal("accepted truncated zstd")
				}
			} else if err != nil || data == nil || len(data.usages) != 4 || data.skipped != 0 {
				t.Fatal("worker did not recover", pad, err)
			}
		}
	}
}
