package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Cached metadata includes local paths and short session titles, which can be
// derived from the first user message. Never store full transcripts or tool output.
// Bump the format whenever extraction semantics change. No cache is authoritative.
const scanFormat = 2

type fileRevision struct {
	Volume, ID                       uint64
	Created, Changed, Modified, Size int64
}

type indexedUsage struct {
	Skill, Project, Source, File, Directory, Session, Turn, Evidence string
	At                                                               time.Time
}
type indexedLog struct {
	Format         int
	Revision       fileRevision
	Session, Title string
	Skipped        int
	HasValidRow    bool
	Rows           []indexedUsage
}

func newTracker() *Tracker {
	t := &Tracker{}
	if os.Getenv("HMCK_DISABLE_STATS_INDEX") == "1" {
		return t
	}
	if os.Getenv("HMCK_V2_ROOT") != "" {
		if file, err := profileFile("scan-v2.sqlite"); err == nil {
			t.indexPath = file
			t.indexSmall = true
		}
	} else if root, err := os.UserCacheDir(); err == nil {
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

// Batch only the writes, without holding a SQLite transaction while walking
// directories or decoding logs. Failure to save does not affect the scan.
type indexBatch struct {
	db    *sql.DB
	mu    sync.Mutex
	rows  []indexRow
	bytes int
}

type indexRow struct {
	key            [32]byte
	digest, parsed []byte
}

func (b *indexBatch) add(row indexRow) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rows = append(b.rows, row)
	b.bytes += len(row.parsed)
	if len(b.rows) >= 100 || b.bytes >= 8<<20 {
		b.flush()
	}
}

// Called under mu or after all workers have finished.
func (b *indexBatch) flush() {
	if len(b.rows) == 0 {
		return
	}
	rows := b.rows
	b.rows, b.bytes = nil, 0
	tx, err := b.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO scans(key,digest,parsed,updated) VALUES (?,?,?,?)")
	if err != nil {
		return
	}
	defer stmt.Close()
	now := time.Now().Unix()
	for i := range rows {
		r := &rows[i]
		if _, err := stmt.Exec(r.key[:], r.digest, r.parsed, now); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

func readIndex(db *sql.DB, key []byte, rev fileRevision, digest []byte, agent string) *transcript {
	var raw []byte
	var entry indexedLog
	query := "SELECT parsed FROM scans WHERE key=? AND length(parsed)<=?"
	args := []any{key, 8 << 20}
	if rev == (fileRevision{}) {
		query += " AND digest=?"
		args = append(args, digest)
	}
	err := db.QueryRow(query, args...).Scan(&raw)
	if err != nil || json.Unmarshal(raw, &entry) != nil || entry.Format != scanFormat || entry.Revision != rev {
		return nil
	}
	t := &transcript{session: entry.Session, title: entry.Title, skipped: entry.Skipped, hasValidRow: entry.HasValidRow}
	t.usages = make([]Usage, 0, len(entry.Rows))
	for _, r := range entry.Rows {
		t.usages = append(t.usages, Usage{Skill: r.Skill, Agent: agent, Project: r.Project, Source: r.Source, file: r.File, directory: r.Directory, session: r.Session, turn: r.Turn, evidence: r.Evidence, At: r.At.Local()})
	}
	return t
}

type scanReader struct {
	ctx context.Context
	io.Reader
}

func (r scanReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// Use the same handle for revision checks and parsing. Never cache a partial
// read or trust a path that was replaced while the handle was open.
func (w *scanWorker) loadLog(ctx context.Context, index *indexBatch, file, agent string, previous *cachedFile) (cachedFile, bool) {
	if ctx.Err() != nil {
		return cachedFile{}, false
	}
	f, err := os.Open(file)
	if err != nil {
		return cachedFile{}, false
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return cachedFile{}, false
	}
	rev := revision(f, before)
	entry := cachedFile{revision: rev}
	var key [32]byte
	if previous != nil && rev != (fileRevision{}) && previous.revision == rev {
		entry.data = previous.data
	} else if index != nil {
		key = sha256.Sum256([]byte(agent + "/" + file))
		var digest []byte
		if rev == (fileRevision{}) {
			h := sha256.New()
			if _, err := io.Copy(h, scanReader{ctx, f}); err != nil {
				return cachedFile{}, false
			}
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return cachedFile{}, false
			}
			digest = h.Sum(nil)
		}
		entry.data = readIndex(index.db, key[:], rev, digest, agent)
	}
	hit := entry.data != nil
	var digest []byte
	if !hit {
		var src io.Reader = f
		h := sha256.New()
		if index != nil {
			src = io.TeeReader(f, h)
		}
		entry.data, err = w.parseFile(ctx, src, file, agent, before.Size())
		if err != nil {
			return cachedFile{}, false
		}
		if index != nil {
			digest = h.Sum(nil)
		}
	}
	after, err := os.Lstat(file)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || revision(f, after) != rev || ctx.Err() != nil {
		return cachedFile{}, false
	}
	if !hit && index != nil {
		t := entry.data
		value := indexedLog{Format: scanFormat, Revision: rev, Session: t.session, Title: t.title, Skipped: t.skipped, HasValidRow: t.hasValidRow}
		value.Rows = make([]indexedUsage, 0, len(t.usages))
		for _, r := range t.usages {
			value.Rows = append(value.Rows, indexedUsage{r.Skill, r.Project, r.Source, r.file, r.directory, r.session, r.turn, r.evidence, r.At})
		}
		if raw, err := json.Marshal(value); err == nil && len(raw) <= 8<<20 {
			index.add(indexRow{key, digest, raw})
		}
	}
	return entry, hit
}
