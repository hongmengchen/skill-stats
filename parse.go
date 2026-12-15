package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	codex  = "Codex"
	claude = "Claude Code"
)

type Usage struct {
	Skill, Agent, Project, Source string
	directory, session            string
	At                            time.Time
	turn                          string
	evidence                      string
}

type transcript struct {
	session, project, turn, directory string
	usages                            []Usage
	skipped                           int
}

var (
	validName   = regexp.MustCompile(`^[\pL\pN_.:@/-]{1,200}$`)
	injected    = regexp.MustCompile(`(?s)^<skill>\s*<name>([^<]+)</name>\s*<path>[^<]+</path>`)
	commandTag  = regexp.MustCompile(`^<command-name>/?([^<]+)</command-name>`)
	readCommand = regexp.MustCompile(`(?im)(?:^|[|;&(]|(?:-command|-l?c)\s+["']?)\s*(?:get-content|cat|type|head|tail|sed|more|bat|gc)\s+([^;\r\n|&]+)`)
	skillFile   = regexp.MustCompile(`(?i)(?:^|[/\s"'])skills/(?:\.system/)?([^/[:space:]"']+)/skill\.md(?:$|[[:space:]"',)\]])`)
	quotedCmd   = regexp.MustCompile("(?s)\\b(?:cmd|command)\\b[\"']?\\s*:\\s*(?:\"((?:\\\\.|[^\"\\\\])*)\"|'((?:\\\\.|[^'\\\\])*)'|`([^`]*)`)")
)

func projectName(cwd string) string {
	if cwd == "" {
		return ""
	}
	return path.Base(strings.ReplaceAll(cwd, `\`, "/"))
}

func (t *transcript) record(agent, name, source, stamp, evidence string) {
	name = strings.TrimSpace(name)
	if !validName.MatchString(name) || t.turn == "" {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		t.skipped++
		return
	}
	t.usages = append(t.usages, Usage{Skill: name, Agent: agent, Project: t.project, directory: t.directory, session: t.session,
		Source: source, At: at.Local(), turn: t.turn, evidence: evidence})
}

func readSkills(command string, found func(string)) {
	command = strings.ReplaceAll(command, `\`, "/")
	for _, read := range readCommand.FindAllStringSubmatch(command, -1) {
		for _, file := range skillFile.FindAllStringSubmatch(read[1], -1) {
			found(file[1])
		}
	}
}

type codexRow struct {
	Type, Timestamp string
	Payload         struct {
		Type, ID, Cwd, Role, Name, Arguments, Input string
		TurnID                                      string `json:"turn_id"`
		CallID                                      string `json:"call_id"`
		Content                                     []struct{ Text string }
	}
}

func (t *transcript) parseCodex(line []byte) {
	// Avoid decoding large tool results and model output into strings.
	if !bytes.Contains(line, []byte("SKILL.md")) && !bytes.Contains(line, []byte("<skill>")) &&
		!bytes.Contains(line, []byte("turn_context")) && !bytes.Contains(line, []byte("session_meta")) &&
		!bytes.Contains(line, []byte("task_started")) {
		if !json.Valid(line) {
			t.skipped++
		}
		return
	}
	var row codexRow
	if json.Unmarshal(line, &row) != nil {
		t.skipped++
		return
	}
	p := row.Payload
	switch row.Type {
	case "session_meta":
		if p.ID != "" {
			t.session = p.ID
		}
		t.directory = p.Cwd
		t.project = projectName(p.Cwd)
		t.turn = t.session + "/initial"
	case "turn_context", "event_msg":
		if row.Type == "event_msg" && p.Type != "task_started" {
			return
		}
		if p.TurnID != "" {
			t.turn = p.TurnID
		}
		if p.Cwd != "" {
			t.directory = p.Cwd
			t.project = projectName(p.Cwd)
		}
	case "response_item":
		found := func(name string) { t.record(codex, name, "文件读取", row.Timestamp, p.CallID) }
		switch p.Type {
		case "message":
			if p.Role != "user" {
				return
			}
			for _, part := range p.Content {
				if m := injected.FindStringSubmatch(strings.TrimSpace(part.Text)); m != nil {
					t.record(codex, m[1], "显式指定", row.Timestamp, "")
				}
			}
		case "function_call":
			switch p.Name {
			case "exec_command", "shell_command", "shell":
				var args struct {
					Cmd     string
					Command json.RawMessage
				}
				if json.Unmarshal([]byte(p.Arguments), &args) != nil {
					t.skipped++
					return
				}
				readSkills(args.Cmd, found)
				var single string
				var argv []string
				if json.Unmarshal(args.Command, &single) == nil {
					readSkills(single, found)
				} else if json.Unmarshal(args.Command, &argv) == nil {
					readSkills(strings.Join(argv, " "), found)
				}
			case "read_file", "Read":
				var args struct {
					Path string
					File string `json:"file_path"`
				}
				if json.Unmarshal([]byte(p.Arguments), &args) == nil {
					readSkills("cat "+args.Path+" "+args.File, found)
				}
			}
		case "custom_tool_call":
			if p.Name != "exec" || !strings.Contains(p.Input, "exec_command") {
				return
			}
			// shortcut: handle literal shell arguments only; computed JS would require executing untrusted logs.
			for _, m := range quotedCmd.FindAllStringSubmatch(p.Input, -1) {
				cmd := strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\'`, `'`).Replace(m[1] + m[2] + m[3])
				readSkills(cmd, found)
			}
		}
	}
}

type claudeBlock struct {
	Type, Name, ID, Text string
	Input                struct{ Skill string }
}

func (t *transcript) parseClaude(line []byte) {
	var row struct {
		Type, Timestamp, SessionID, UUID, Cwd, AttributionSkill, AgentID string
		IsMeta                                                           bool
		Message                                                          struct{ Content json.RawMessage }
	}
	if json.Unmarshal(line, &row) != nil {
		t.skipped++
		return
	}
	if row.Type != "user" && row.Type != "assistant" {
		return
	}
	if row.SessionID != "" {
		t.session = row.SessionID
	}
	if row.Cwd != "" {
		t.directory = row.Cwd
		t.project = projectName(row.Cwd)
	}
	raw := row.Message.Content
	var blocks []claudeBlock
	var text string
	if len(raw) > 0 && raw[0] == '[' {
		if json.Unmarshal(raw, &blocks) != nil {
			t.skipped++
			return
		}
		for _, b := range blocks {
			if b.Type == "tool_result" && row.Type == "user" {
				return
			}
			if b.Type == "text" && text == "" {
				text = b.Text
			}
		}
	} else if json.Unmarshal(raw, &text) != nil {
		return
	}
	if row.Type == "user" {
		if row.IsMeta || text == "" {
			return
		}
		id := row.UUID
		if id == "" {
			id = t.session + "/" + row.AgentID + "/" + row.Timestamp
		}
		t.turn = id
		if m := commandTag.FindStringSubmatch(strings.TrimSpace(text)); m != nil && strings.Contains(text, "<command-message>") {
			t.record(claude, m[1], "斜杠命令", row.Timestamp, row.UUID)
		}
		return
	}
	for _, b := range blocks {
		if b.Type == "tool_use" && b.Name == "Skill" {
			t.record(claude, b.Input.Skill, "Skill 调用", row.Timestamp, b.ID)
		}
	}
	if row.AttributionSkill != "" {
		t.record(claude, row.AttributionSkill, "归属记录", row.Timestamp, row.UUID)
	}
}

func parse(r io.Reader, agent, filename string) (transcript, error) {
	t := transcript{session: filename, turn: filename + "/initial"}
	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, more, err := reader.ReadLine()
		if err == io.EOF {
			return t, nil
		}
		if err != nil {
			return t, err
		}
		if more {
			// ReadLine reuses its buffer. Discard oversized records without losing the rest of the file.
			const limit = 64 << 20
			data := bytes.Clone(line)
			for more {
				line, more, err = reader.ReadLine()
				if err != nil && err != io.EOF {
					return t, err
				}
				if len(data) <= limit {
					data = append(data, line...)
				}
			}
			if len(data) > limit {
				t.skipped++
				continue
			}
			line = data
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if agent == codex {
			t.parseCodex(line)
		} else {
			t.parseClaude(line)
		}
	}
}
