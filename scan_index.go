package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Cached metadata includes local paths and short session titles, which can be
// derived from the first user message. Never store full transcripts or tool output.
// Bump the format whenever extraction semantics change. No cache is authoritative.
const scanFormat = 1

type indexedUsage struct {
	Skill, Project, Source, File, Directory, Session, Turn, Evidence string
	At                                                               time.Time
}
type indexedLog struct {
	Format         int
	Session, Title string
	Skipped        int
	Rows           []indexedUsage
}

func newTracker() *Tracker {
	t := &Tracker{}
	if root, err := os.UserCacheDir(); err == nil && os.Getenv("HMCK_DISABLE_STATS_INDEX") != "1" {
		t.indexPath = filepath.Join(root, "hmck", "skill-stats", "scan-v1.sqlite")
	}
	return t
}

func openIndex(file string) *sql.DB {
	if file == "" || os.MkdirAll(filepath.Dir(file), 0700) != nil {
		return nil
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return nil
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE TABLE IF NOT EXISTS scans (
   key BLOB PRIMARY KEY, digest BLOB NOT NULL, parsed BLOB NOT NULL, updated INTEGER NOT NULL
 ) WITHOUT ROWID`); err != nil {
		db.Close()
		return nil
	}
	// Bound retention of orphaned entries even if a log root is no longer configured.
	_, _ = db.Exec("DELETE FROM scans WHERE updated < ?", time.Now().AddDate(0, 0, -30).Unix())
	return db
}

func loadIndexed(db *sql.DB, file, agent string, info os.FileInfo) (*transcript, bool) {
	if db == nil || (info.Size() < 128<<10 && !strings.HasSuffix(strings.ToLower(file), ".zst")) {
		t, _ := parseFile(file, agent, info)
		return t, false
	}
	key := sha256.Sum256([]byte(agent + "/" + file))
	// Only hash a file ahead of parsing when a cache hit is possible.
	// Always bind a fresh entry to the bytes consumed by the parser itself.
	var exists int
	if db.QueryRow("SELECT 1 FROM scans WHERE key=?", key[:]).Scan(&exists) == nil {
		if t, ok := readIndex(db, key[:], file, agent, info); ok {
			return t, true
		}
	}
	h := sha256.New()
	t, err := parseFileWithDigest(file, agent, info, h)
	if err != nil {
		return nil, false
	}
	digest := h.Sum(nil)
	entry := indexedLog{Format: scanFormat, Session: t.session, Title: t.title, Skipped: t.skipped}
	for _, r := range t.usages {
		entry.Rows = append(entry.Rows, indexedUsage{r.Skill, r.Project, r.Source, r.file, r.directory, r.session, r.turn, r.evidence, r.At})
	}
	if b, err := json.Marshal(entry); err == nil && len(b) <= 8<<20 {
		_, _ = db.Exec("INSERT OR REPLACE INTO scans(key,digest,parsed,updated) VALUES (?,?,?,?)", key[:], digest, b, time.Now().Unix())
	}
	return t, false
}

func readIndex(db *sql.DB, key []byte, file, agent string, info os.FileInfo) (*transcript, bool) {
	f, err := os.Open(file)
	if err != nil {
		return nil, false
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil || n != info.Size() {
		return nil, false
	}
	after, err := os.Stat(file)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return nil, false
	}
	digest := h.Sum(nil)
	var raw []byte
	var entry indexedLog
	err = db.QueryRow("SELECT parsed FROM scans WHERE key=? AND digest=? AND length(parsed)<=?", key, digest, 8<<20).Scan(&raw)
	if err == nil && json.Unmarshal(raw, &entry) == nil && entry.Format == scanFormat {
		t := &transcript{session: entry.Session, title: entry.Title, skipped: entry.Skipped}
		for _, r := range entry.Rows {
			t.usages = append(t.usages, Usage{Skill: r.Skill, Agent: agent, Project: r.Project, Source: r.Source, file: r.File, directory: r.Directory, session: r.Session, turn: r.Turn, evidence: r.Evidence, At: r.At.Local()})
		}
		return t, true
	}
	return nil, false
}
