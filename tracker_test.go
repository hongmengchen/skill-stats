package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLog(t *testing.T, root, dir, name, data string) string {
	t.Helper()
	folder := filepath.Join(root, dir)
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(folder, name+".jsonl")
	if err := os.WriteFile(filename, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

const cxLog = `{"type":"session_meta","payload":{"id":"s","cwd":"C:\\repo\\demo"}}
{"type":"event_msg","payload":{"type":"task_started","turn_id":"1"}}
{"timestamp":"2026-09-05T10:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"text":"<skill>\n<name>review</name>\n<path>/skills/review/SKILL.md</path>\n</skill>"}]}}
{"timestamp":"2026-09-05T10:01:00Z","type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{\"cmd\":\"Get-Content -LiteralPath 'C:\\\\skills\\\\review\\\\SKILL.md'\"}"}}
{"timestamp":"2026-09-05T10:02:00Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"rg --files /skills/fake/SKILL.md\"}"}}
{"timestamp":"2026-09-05T10:03:00Z","type":"response_item","payload":{"type":"function_call_output","output":"cat /skills/fake/SKILL.md"}}
{"type":"turn_context","payload":{"turn_id":"2"}}
{"timestamp":"2026-09-07T10:00:00Z","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","call_id":"c2","input":"await tools.exec_command({cmd:\"cat /a/skills/review/SKILL.md\"})"}}
{"timestamp":"2026-09-07T10:01:00Z","type":"response_item","payload":{"type":"function_call","name":"shell_command","call_id":"c3","arguments":"{\"command\":\"Get-Content C:\\\\skills\\\\audit\\\\SKILL.md\"}"}}
`
const ccLog = `{"type":"user","sessionId":"x","cwd":"/home/demo","uuid":"u","message":{"content":"test"}}
{"timestamp":"2026-09-08T10:00:00Z","type":"assistant","uuid":"a","message":{"content":[{"type":"tool_use","name":"Skill","id":"c","input":{"skill":"review"}}]}}
{"type":"user","uuid":"tool","message":{"content":[{"type":"tool_result"}]}}
{"timestamp":"2026-09-08T10:01:00Z","type":"assistant","attributionSkill":"review","message":{"content":[]}}
{"type":"user","uuid":"m","isMeta":true,"message":{"content":"internal"}}
{"timestamp":"2026-09-08T10:02:00Z","type":"assistant","attributionSkill":"review","message":{"content":[]}}
{"type":"user","uuid":"u2","timestamp":"2026-09-08T11:00:00Z","message":{"content":"<command-name>/plugin:check</command-name><command-message>plugin:check</command-message>"}}
{"timestamp":"2026-09-08T11:00:10Z","type":"assistant","attributionSkill":"plugin:check","message":{"content":[]}}
`

func TestScan(t *testing.T) {
	root := t.TempDir()
	var tracker Tracker
	if len(tracker.Scan(root, root, root).Missing) != 3 {
		t.Fatal("missing roots")
	}
	file := writeLog(t, root, "sessions/2026", "active", cxLog)
	writeLog(t, root, "archived_sessions", "copy", cxLog)
	writeLog(t, root, "projects/demo", "claude", ccLog+"broken\n")
	report := tracker.Scan(root, root, root)
	if report.Sessions != 2 || report.Skipped != 1 || report.Failed != 0 {
		t.Fatal(report)
	}
	stats := tracker.GetStats(Filter{})
	if stats.Total != 5 || len(stats.Ranks) != 3 || stats.Days != 3 {
		t.Fatal(stats)
	}
	first := stats.Ranks[0]
	if first.Skill != "review" || first.Count != 3 || first.Codex != 2 || first.Claude != 1 {
		t.Fatal(first)
	}
	history := tracker.GetHistory(Filter{}, "review")
	if len(history) != 3 || history[0].Agent != claude || history[2].Source != "显式指定" || history[2].Project != "demo" {
		t.Fatal(history)
	}
	day := history[0].At.Format(time.DateOnly)
	if tracker.GetStats(Filter{Start: day, End: day, Agent: claude}).Total != 2 {
		t.Fatal("inclusive dates")
	}
	if len(tracker.GetHistory(Filter{Agent: codex}, "review")) != 2 {
		t.Fatal("agent filter")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	tracker.Scan(root, root, root)
	if tracker.GetStats(Filter{}).Total != 5 {
		t.Fatal("archive should survive")
	}
	writeLog(t, root, "archived_sessions", "copy", "")
	tracker.Scan(root, root, root)
	if tracker.GetStats(Filter{}).Total != 2 {
		t.Fatal("stale cache")
	}
}

func TestReadSignals(t *testing.T) {
	for cmd, want := range map[string]string{
		`cat skills/example/SKILL.md`: "example",
		`Get-Content -Path "C:\projects with spaces\.codex\skills\.system\builder\SKILL.md"`: "builder",
		`bash -lc 'sed -n "1,40p" /repo/.agents/skills/example/SKILL.md'`:                    "example",
		`echo "cat /skills/ignored/SKILL.md"`:                                                "",
		`rg --files /a/skills/ignored/SKILL.md`:                                              "",
	} {
		got := ""
		readSkills(cmd, func(name, _ string) { got += name })
		if got != want {
			t.Errorf("%q gave %q, want %q", cmd, got, want)
		}
	}
}

func TestLargeLineAndPrivacy(t *testing.T) {
	raw := `{"type":"response_item","payload":{"type":"function_call_output","output":"` + strings.Repeat("x", 9<<20) + `"}}`
	var w scanWorker
	parsed, err := w.parse(strings.NewReader(raw+"\n"+cxLog), codex, "fixture")
	if err != nil || len(parsed.usages) != 4 || parsed.skipped != 0 {
		t.Fatal(err, len(parsed.usages), parsed.skipped)
	}
	public, err := json.Marshal(parsed.usages)
	if err != nil || strings.Contains(string(public), "SKILL.md") || strings.Contains(string(public), "repo") || strings.Contains(string(public), "c1") {
		t.Fatal("unexpected private data")
	}
}

func TestProjectScope(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "sessions", "one", cxLog)
	tr := new(Tracker)
	tr.Scan(root, root, root)
	f := Filter{Project: `C:\repo\demo`}
	all := tr.GetStats(f)
	if all.Total == 0 || all.Total != tr.GetStats(Filter{}).Total {
		t.Fatal(all)
	}
	f.Project = `C:\elsewhere\demo`
	if tr.GetStats(f).Total != 0 {
		t.Fatal("same folder name leaked across projects")
	}
}
