package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	codex       = "Codex"
	claude      = "Claude Code"
	antigravity = "Antigravity"
)

type Usage struct {
	Skill, Agent, Project, Source, Title string
	SessionGroup                         int
	file                                 string
	directory, session                   string
	At                                   time.Time
	turn                                 string
	evidence                             string
}

type transcript struct {
	session, project, turn, directory, title string
	usages                                   []Usage
	skipped                                  int
	named                                    bool
	hasValidRow                              bool
}

var (
	validName       = regexp.MustCompile(`^[\pL\pN_.:@/-]{1,200}$`)
	injected        = regexp.MustCompile(`(?s)^<skill>\s*<name>([^<]+)</name>\s*<path>([^<]+)</path>`)
	commandTag      = regexp.MustCompile(`^<command-name>/?([^<]+)</command-name>`)
	readCommand     = regexp.MustCompile(`(?im)(?:^|[|;&(]|(?:-command|-l?c)\s+["']?)\s*(?:get-content|cat|type|head|tail|sed|more|bat|gc)\s+([^;\r\n|&]+)`)
	skillFile       = regexp.MustCompile(`(?i)(?:^|[/\s"'])skills/(?:\.system/)?([^/[:space:]"']+)/skill\.md(?:$|[[:space:]"',)\]])`)
	unescapeCommand = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\'`, `'`)
	quotedCmd       = regexp.MustCompile("(?s)\\b(?:cmd|command)\\b[\"']?\\s*:\\s*(?:\"((?:\\\\.|[^\"\\\\])*)\"|'((?:\\\\.|[^'\\\\])*)'|`([^`]*)`)")
)

func projectName(cwd string) string {
	if cwd == "" {
		return ""
	}
	return path.Base(strings.ReplaceAll(cwd, `\`, "/"))
}

func (t *transcript) record(agent, name, source, stamp, evidence string, file string) {
	name = strings.TrimSpace(name)
	if !validName.MatchString(name) || t.turn == "" {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		t.skipped++
		return
	}
	t.usages = append(t.usages, Usage{Skill: strings.Clone(name), Agent: agent, Project: t.project, directory: t.directory, session: t.session,
		Source: source, file: strings.Clone(file), At: at.Local(), turn: t.turn, evidence: evidence})
}

func readSkills(command string, found func(string, string)) {
	command = strings.ReplaceAll(command, `\`, "/")
	for _, read := range readCommand.FindAllStringSubmatch(command, -1) {
		for _, loc := range skillFile.FindAllStringSubmatchIndex(read[1], -1) {
			line := read[1]
			prefix := line[:loc[2]]
			start := strings.LastIndexAny(prefix, " \t") + 1
			if i := strings.LastIndexAny(prefix, "'\""); i >= 0 && (i == 0 || prefix[i-1] == ' ') {
				start = i + 1
			}
			found(line[loc[2]:loc[3]], line[start:loc[3]+len("/SKILL.md")])
		}
	}
}

type codexRow struct {
	Type, Timestamp string
	Payload         struct {
		Type, ID, Cwd, Role, Name, Arguments, Input, Message string
		TurnID                                               string `json:"turn_id"`
		CallID                                               string `json:"call_id"`
		Content                                              []struct{ Text string }
	}
}

func (t *transcript) parseCodex(line []byte) {
	// Avoid decoding large tool results and model output into strings.
	if !bytes.Contains(line, []byte("SKILL.md")) && !bytes.Contains(line, []byte("<skill>")) &&
		!bytes.Contains(line, []byte("turn_context")) && !bytes.Contains(line, []byte("session_meta")) &&
		!bytes.Contains(line, []byte("task_started")) && (t.title != "" || !bytes.Contains(line, []byte("user_message"))) {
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
		if p.Type == "user_message" && t.title == "" {
			t.title = shortTitle(p.Message)
		}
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
		found := func(name, file string) { t.record(codex, name, "文件读取", row.Timestamp, p.CallID, file) }
		switch p.Type {
		case "message":
			if p.Role != "user" {
				return
			}
			for _, part := range p.Content {
				if m := injected.FindStringSubmatch(strings.TrimSpace(part.Text)); m != nil {
					t.record(codex, m[1], "显式指定", row.Timestamp, "", m[2])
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
				cmd := unescapeCommand.Replace(m[1] + m[2] + m[3])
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
		Type, Timestamp, SessionID, UUID, Cwd, AttributionSkill, AgentID, CustomTitle, AiTitle string
		IsMeta                                                                                 bool
		Message                                                                                struct{ Content json.RawMessage }
	}
	if json.Unmarshal(line, &row) != nil {
		t.skipped++
		return
	}
	if row.Type == "custom-title" {
		t.named = true
		t.title = shortTitle(row.CustomTitle)
		return
	}
	if row.Type == "ai-title" && row.AiTitle != "" && !t.named {
		t.title = shortTitle(row.AiTitle)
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
		if t.title == "" && !strings.HasPrefix(text, "<") {
			t.title = shortTitle(text)
		}
		t.turn = id
		if m := commandTag.FindStringSubmatch(strings.TrimSpace(text)); m != nil && strings.Contains(text, "<command-message>") {
			t.record(claude, m[1], "斜杠命令", row.Timestamp, row.UUID, "")
		}
		return
	}
	for _, b := range blocks {
		if b.Type == "tool_use" && b.Name == "Skill" {
			t.record(claude, b.Input.Skill, "Skill 调用", row.Timestamp, b.ID, "")
		}
	}
	if row.AttributionSkill != "" {
		t.record(claude, row.AttributionSkill, "归属记录", row.Timestamp, row.UUID, "")
	}
}

func (w *scanWorker) parse(r io.Reader, agent, filename string) (transcript, error) {
	t := transcript{session: filename, turn: filename + "/initial"}
	if agent == antigravity {
		t.session = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(filename))))
		t.turn = t.session + "/initial"
	}
	if w.reader == nil {
		w.reader = bufio.NewReaderSize(r, 64<<10)
	} else {
		w.reader.Reset(r)
	}
	// ReadSlice preserves non-EOF errors accompanying an unterminated final
	// row. ReadLine can swallow those errors, caching a truncated stream.
	const limit = 64 << 20
	var scratch []byte
	for {
		line, err := w.reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			scratch = scratch[:0]
			oversized := false
			for err == bufio.ErrBufferFull {
				if len(scratch) < limit {
					scratch = append(scratch, line...)
				} else {
					oversized = true
				}
				line, err = w.reader.ReadSlice('\n')
			}
			if err != nil && err != io.EOF {
				return t, err
			}
			tail := bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
			if oversized || len(scratch)+len(tail) > limit {
				t.skipped++
				scratch = nil
				continue
			}
			line = append(scratch, tail...)
			if cap(line) <= 2<<20 {
				scratch = line[:0]
			} else {
				scratch = nil
			}
		}
		if err == io.EOF && len(line) == 0 {
			return t, nil
		}
		if err != nil && err != io.EOF {
			return t, err
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if agent == codex && !t.hasValidRow && json.Valid(line) {
			t.hasValidRow = true
		}
		switch agent {
		case codex:
			t.parseCodex(line)
		case claude:
			t.parseClaude(line)
		case antigravity:
			t.parseAntigravity(line)
		}
	}
}

func shortTitle(s string) string {
	s = strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	count := 0
	for pos := range s {
		if count == 120 {
			return s[:pos] + "…"
		}
		count++
	}
	return strings.Clone(s)
}

func (t *transcript) parseAntigravity(line []byte) {
	var row struct {
		Type, Content, Status string
		Step                  int    `json:"step_index"`
		At                    string `json:"created_at"`
		Calls                 []struct {
			Name string
			Args struct{ Path, AbsolutePath, CommandLine string }
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &row) != nil {
		t.skipped++
		return
	}
	switch row.Type {
	case "USER_INPUT":
		t.turn = t.session + "/" + strconv.Itoa(row.Step) + "/" + row.At
		if t.title == "" {
			text := row.Content
			if _, rest, ok := strings.Cut(text, "<USER_REQUEST>"); ok {
				text, _, _ = strings.Cut(rest, "</USER_REQUEST>")
			}
			t.title = shortTitle(strings.TrimSpace(text))
		}
	case "PLANNER_RESPONSE":
		if row.Status != "" && row.Status != "DONE" {
			return
		}
		found := func(name, file string) { t.record(antigravity, name, "文件读取", row.At, "", file) }
		for _, call := range row.Calls {
			switch call.Name {
			case "read_file", "view_file":
				file := call.Args.Path
				if file == "" {
					file = call.Args.AbsolutePath
				}
				file = strings.ReplaceAll(file, "\\", "/")
				if strings.HasSuffix(strings.ToLower(file), "/skill.md") && skillFile.MatchString(file) {
					found(path.Base(path.Dir(file)), file)
				}
			case "run_command":
				readSkills(call.Args.CommandLine, found)
			}
		}
	}
}
