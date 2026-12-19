//go:build !plugin && windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionVersion(t *testing.T) {
	for _, tc := range []struct {
		ms, ls uint32
		ok     bool
	}{
		{1<<16 | 8, 3 << 16, false}, {1<<16 | 8, 4 << 16, true},
		{1<<16 | 9, 0, true}, {2 << 16, 0, true}, {0, 0, false},
	} {
		if supportsSessionVersion(tc.ms, tc.ls) != tc.ok {
			t.Fatalf("unexpected version %x %x", tc.ms, tc.ls)
		}
	}
}

func TestWindowsVersionReader(t *testing.T) {
	kernel := filepath.Join(os.Getenv("SystemRoot"), "System32", "kernel32.dll")
	if !supportsSessionLaunch(kernel) {
		t.Fatal("could not read system file version")
	}
	if supportsSessionLaunch(filepath.Join(t.TempDir(), "missing.exe")) {
		t.Fatal("missing file accepted")
	}
}

func TestBuiltSessionBinaryVersion(t *testing.T) {
	exe := os.Getenv("SKILL_STATS_TEST_SESSION_BINARY")
	if exe == "" {
		t.Skip("built session binary not supplied")
	}
	if !supportsSessionLaunch(exe) {
		t.Fatal("built Harness Sessions binary was not recognized")
	}
}
