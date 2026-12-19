package main

import (
	"os"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/sys/windows"
)

func TestWarmScanDoesNotReadLogBytes(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HMCK_V2_ROOT", root)
	t.Setenv("HMCK_DISABLE_STATS_INDEX", "")
	small := writeLog(t, root, "sessions", "small", cxLog)
	large := writeLog(t, root, "sessions", "large", strings.Repeat("{}\n", 50000)+cxLog)
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	compressed := fixtureFile(t, root, "archived_sessions/archived.jsonl.zst", string(encoder.EncodeAll([]byte(cxLog), nil)))
	check := func(tr *Tracker) {
		t.Helper()
		report := tr.Scan(root, root, root)
		if report.Failed != 0 || report.Sessions != 1 || tr.GetStats(Filter{}).Total != 3 || len(tr.cache) != 3 {
			t.Fatal("unexpected scan", report)
		}
	}
	tr := newTracker()
	check(tr)
	// An exclusive byte-range lock still permits reading file identity. A
	// digest pass, even just sampling the first block, now fails on Windows.
	for _, path := range []string{small, large, compressed} {
		f, err := os.OpenFile(path, os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, ^uint32(0), 0, &windows.Overlapped{}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(path); err == nil {
			t.Fatal("fixture is not locked")
		}
	}
	check(tr)
	check(newTracker())
}
