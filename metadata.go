package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"
)

var gravityFolders = []string{"antigravity", "antigravity-cli", "antigravity-insiders"}

func gravityLog(file, root string) bool {
	rel, err := filepath.Rel(root, file)
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || len(parts) != 4 || parts[1] != ".system_generated" || parts[2] != "logs" {
		return false
	}
	switch parts[3] {
	case "transcript_full.jsonl":
		return true
	case "transcript.jsonl":
		full, err := os.Stat(filepath.Join(filepath.Dir(file), "transcript_full.jsonl"))
		return err != nil || full.Size() == 0
	}
	return false
}

type sessionMeta struct{ title, cwd string }

func workspace(uris string) string {
	var paths []string
	if json.Unmarshal([]byte(uris), &paths) != nil {
		return ""
	}
	for _, s := range paths {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "file" || u.Host != "" {
			continue
		}
		p := u.Path
		if runtime.GOOS == "windows" {
			p = strings.TrimPrefix(p, "/")
		}
		if filepath.IsAbs(p) {
			return filepath.FromSlash(p)
		}
	}
	return ""
}

// Indexes are optional. A missing, locked or newer schema must not block log scanning.
func sessionIndex(ctx context.Context, agent, home string) map[string]sessionMeta {
	index := map[string]sessionMeta{}
	query := func(file, statement string) bool {
		file, err := filepath.Abs(file)
		if err != nil {
			return false
		}
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			return false
		}
		p := filepath.ToSlash(file)
		if runtime.GOOS == "windows" {
			p = "/" + p
		}
		u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)"}
		db, err := sql.Open("sqlite", u.String())
		if err != nil {
			return false
		}
		defer db.Close()
		rows, err := db.QueryContext(ctx, statement)
		if err != nil {
			return false
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var title, folder sql.NullString
			if rows.Scan(&id, &title, &folder) != nil {
				continue
			}
			m := index[id]
			if m.title == "" {
				m.title = shortTitle(title.String)
			}
			if m.cwd == "" {
				m.cwd = workspace(folder.String)
			}
			index[id] = m
		}
		return rows.Err() == nil
	}
	switch agent {
	case codex:
		file := filepath.Join(home, "state_5.sqlite")
		if !query(file, "SELECT id,substr(coalesce(nullif(name,''),title),1,240),NULL FROM threads") {
			query(file, "SELECT id,substr(title,1,240),NULL FROM threads")
		}
		if f, err := os.Open(filepath.Join(home, "session_index.jsonl")); err == nil {
			defer f.Close()
			s := bufio.NewScanner(f)
			for ctx.Err() == nil && s.Scan() {
				var r struct {
					ID   string
					Name string `json:"thread_name"`
				}
				if json.Unmarshal(s.Bytes(), &r) == nil && r.Name != "" {
					index[r.ID] = sessionMeta{title: shortTitle(r.Name)}
				}
			}
		}
	case antigravity:
		for _, dir := range gravityFolders {
			query(filepath.Join(home, dir, "conversation_summaries.db"), "SELECT conversation_id,substr(title,1,240),workspace_uris FROM conversation_summaries")
		}
	}
	return index
}
