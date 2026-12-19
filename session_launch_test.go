//go:build !plugin

package main

import (
	"testing"
	"time"
)

func TestOpenSessionRejectsInvalidRecords(t *testing.T) {
	tkr := &Tracker{records: []Usage{{Skill: "test", Agent: codex, session: "../invalid", At: time.Now()}}}
	for _, i := range []int{-1, 0, 1} {
		if err := tkr.OpenSession(Filter{}, "test", i); err == nil {
			t.Fatalf("index %d accepted", i)
		}
	}
}
