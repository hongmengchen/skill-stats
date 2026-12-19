package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// Measure full scans, including directory traversal, merge and deduplication.
// Only memory reuses a Tracker. SQLite reopens a pre-populated index each time.
func BenchmarkScanFixtures(b *testing.B) {
	for _, mode := range []string{"plain", "zstd", "memory", "sqlite", "longRows"} {
		b.Run(mode, func(b *testing.B) {
			root := b.TempDir()
			dir := filepath.Join(root, "sessions")
			if err := os.MkdirAll(dir, 0700); err != nil {
				b.Fatal(err)
			}
			encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
			if err != nil {
				b.Fatal(err)
			}
			defer encoder.Close()
			count := 96
			if mode == "longRows" {
				count = 1
			}
			for i := 0; i < count; i++ {
				name := fmt.Sprintf("session-%03d", i)
				data := strings.NewReplacer("\"id\":\"s\"", "\"id\":\""+name+"\"", "\"turn_id\":\"", "\"turn_id\":\""+name, "\"call_id\":\"", "\"call_id\":\""+name).Replace(cxLog)
				file := filepath.Join(dir, name+".jsonl")
				if mode == "longRows" {
					data += strings.Repeat("{\"output\":\""+strings.Repeat("x", 256<<10)+"\"}\n", 24)
				}
				raw := []byte(data)
				if mode == "zstd" || mode == "sqlite" {
					raw = encoder.EncodeAll(raw, nil)
					file += ".zst"
				}
				if err := os.WriteFile(file, raw, 0600); err != nil {
					b.Fatal(err)
				}
			}
			var tr Tracker
			if mode == "sqlite" {
				tr.indexPath = filepath.Join(root, "scan.sqlite")
			}
			scan := func() {
				report := tr.Scan(root, root, root)
				if report.Failed != 0 || report.Sessions != count || len(tr.records) != count*3 {
					b.Fatal(report, len(tr.records))
				}
			}
			if mode == "memory" || mode == "sqlite" {
				scan()
			}
			for b.Loop() {
				if mode != "memory" {
					tr = Tracker{indexPath: tr.indexPath}
				}
				scan()
			}
		})
	}
}
