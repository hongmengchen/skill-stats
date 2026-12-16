package main

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGravityInsights(t *testing.T) {
	root := t.TempDir()
	dir := "antigravity/brain/session-one/.system_generated/logs"
	const rows = `{"type":"USER_INPUT","step_index":1,"created_at":"2026-06-01T00:00:00Z","content":"<USER_REQUEST>Short prompt</USER_REQUEST>"}
{"type":"PLANNER_RESPONSE","created_at":"2026-06-01T00:00:01Z","status":"DONE","tool_calls":[{"name":"read_file","args":{"Path":"/test/skills/guide/SKILL.md"}},{"name":"read_file","args":{"Path":"/test/skills/guide/SKILL.md"}},{"name":"write_file","args":{"Path":"/test/skills/no/SKILL.md"}}]}
{"type":"USER_INPUT","step_index":8,"created_at":"2026-06-02T00:00:00Z","content":"follow-up"}
{"type":"PLANNER_RESPONSE","created_at":"2026-06-02T00:00:01Z","tool_calls":[{"name":"view_file","args":{"AbsolutePath":"/test/skills/guide/SKILL.md"}}]}
`
	full := writeLog(t, root, dir, "transcript_full", rows)
	writeLog(t, root, dir, "transcript", strings.ReplaceAll(rows, "guide", "stale"))
	writeLog(t, root, strings.Replace(dir, "antigravity", "antigravity-cli", 1), "transcript", rows)
	writeLog(t, root, "antigravity/brain/session-one/artifacts", "fake", rows)
	db, err := sql.Open("sqlite", filepath.Join(root, "antigravity", "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE conversation_summaries(conversation_id,title,workspace_uris)"); err != nil {
		t.Fatal(err)
	}
	path := "/" + strings.TrimPrefix(filepath.ToSlash(filepath.Join(root, "demo app")), "/")
	uris, _ := json.Marshal([]string{(&url.URL{Scheme: "file", Path: path}).String()})
	if _, err = db.Exec("INSERT INTO conversation_summaries VALUES(?,?,?)", "session-one", "Demo title", string(uris)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	var tr Tracker
	report := tr.Scan(root, root, root)
	f := Filter{Agent: antigravity, Project: filepath.Join(root, "demo app")}
	s := tr.GetStats(f)
	if report.Sessions != 1 || s.Total != 2 || s.Days != 2 || s.Ranks[0].Sessions != 1 || s.Ranks[0].Antigravity != 2 || s.Ranks[0].Claude != 0 {
		t.Fatal(report, s)
	}
	hist := tr.GetHistory(f, "guide")
	if len(hist) != 2 || hist[0].SessionGroup != 1 || hist[1].SessionGroup != 1 || hist[0].Title != "Demo title" || !hist[0].At.After(hist[1].At) {
		t.Fatal(hist)
	}
	if err = os.Remove(full); err != nil {
		t.Fatal(err)
	}
	tr.Scan(root, root, root)
	if len(tr.GetHistory(f, "stale")) != 2 {
		t.Fatal("missing fallback")
	}
}

func TestTitlesAndLocalPreview(t *testing.T) {
	root := t.TempDir()
	t.Setenv("USERPROFILE", root)
	t.Setenv("HOME", root)
	writeLog(t, root, "sessions", "session", cxLog)
	writeLog(t, root, "projects", "claude", ccLog+`{"type":"custom-title","customTitle":"Named chat"}
{"type":"ai-title","aiTitle":"Automatic title"}
`)
	writeLog(t, root, ".", "session_index", `{"id":"s","thread_name":"Renamed chat"}`)
	var tr Tracker
	tr.Scan(root, root, root)
	f := Filter{Agent: codex}
	if tr.GetHistory(f, "review")[0].Title != "Renamed chat" || tr.GetHistory(Filter{Agent: claude}, "review")[0].Title != "Named chat" {
		t.Fatal("missing native titles")
	}
	writeLog(t, root, ".", "session_index", `{"id":"s","thread_name":"Second title"}`)
	tr.Scan(root, root, root)
	if tr.GetHistory(f, "review")[0].Title != "Second title" {
		t.Fatal("stale title")
	}
	dir := filepath.Join(root, "skills", "review")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	body := "<script>no execution</script>" + strings.Repeat("中", 100000)
	file := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	p := tr.Preview(f, "review")
	if p.Directory != dir || !p.Truncated || !strings.HasPrefix(body, p.Content) || len(p.Content) < 260000 {
		t.Fatal("preview or UTF-8 boundary")
	}
	for _, key := range []string{"../review", "missing", "review/../../secret", "."} {
		if tr.Preview(f, key).Directory != "" {
			t.Fatal("unexpected access")
		}
	}
	if tr.Preview(Filter{Agent: antigravity}, "review").Directory != "" {
		t.Fatal("wrong agent")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "session_index.jsonl"), file); err == nil && tr.Preview(f, "review").Directory != "" {
		t.Fatal("escaped skill root")
	}
}

func TestConcurrentFilesKeepDistinctSessionsAndScope(t *testing.T) {
	root := t.TempDir()
	const n = 15
	for i := 0; i < n; i++ {
		key := string(rune('a' + i))
		log := strings.NewReplacer("\"sessionId\":\"x\"", "\"sessionId\":\"session-"+key+"\"", "\"uuid\":\"", "\"uuid\":\""+key+"-", "\"id\":\"c\"", "\"id\":\"call-"+key+"\"").Replace(ccLog)
		writeLog(t, root, "projects/demo", key, log)
	}
	plugin := filepath.Join(root, "plugins", "cache", "market", "plugin", "1.2.3", "skills", "check")
	if err := os.MkdirAll(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "SKILL.md"), []byte("# Sample"), 0600); err != nil {
		t.Fatal(err)
	}
	var tr Tracker
	for i := 0; i < 3; i++ {
		report := tr.Scan(root, root, root)
		hist := tr.GetHistory(Filter{}, "review")
		if report.Sessions != n || len(hist) != n || tr.GetStats(Filter{}).Ranks[0].Sessions != n {
			t.Fatal("merged sessions with identical titles")
		}
		for j, r := range hist {
			if r.SessionGroup != j+1 || r.Title != "test" {
				t.Fatal("unstable group")
			}
		}
	}
	if p := tr.Preview(Filter{}, "plugin:check"); p.Directory != plugin || p.Content != "# Sample" {
		t.Fatal("wrong plugin path")
	}
}
