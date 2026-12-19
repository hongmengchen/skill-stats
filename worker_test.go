//go:build plugin

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkerProtocol(t *testing.T) {
	home := isolatedInventory(t)
	t.Setenv("HMCK_V2_ROOT", home)
	writeLog(t, home, ".codex/sessions", "demo", cxLog)
	input := strings.Join([]string{
		`{"id":"1","method":"$hello","args":[]}`,
		`not a request`,
		`{"id":"2","method":"SaveSettings","args":[null]}`,
		`{"id":"3","method":"$update","args":[]}`,
		`{"id":"4","method":"LoadSettings","args":["legacy","legacy"]}`,
		`{"id":"5","method":"Scan","args":["",""]}`,
		`{"id":"6","method":"GetStats","args":[{}]}`,
		`{"id":"7","method":"SaveSettings","args":[{"Theme":"dark"}]}`,
		`{"id":"8","method":"LoadSettings","args":[]}`,
	}, "\r\n")
	var output bytes.Buffer
	serve(newTracker(), strings.NewReader(input), &output)
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 9 {
		t.Fatal(output.String())
	}
	for i, line := range lines {
		var reply map[string]any
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatal(err)
		}
		if _, ok := reply["value"]; !ok || reply["id"] != []string{"1", "", "2", "3", "4", "5", "6", "7", "8"}[i] {
			t.Fatal(line)
		}
		if i >= 1 && i <= 3 {
			if len(reply) != 3 || reply["error"] != "invalid request" {
				t.Fatal(line)
			}
		} else if len(reply) != 2 {
			t.Fatal(line)
		}
	}
	if lines[0] != `{"id":"1","value":{"id":"skill-stats","protocol":2}}` ||
		!strings.Contains(lines[4], `"Codex":""`) || !strings.Contains(lines[5], `"Sessions":1`) ||
		!strings.Contains(lines[6], `"Total":3`) || lines[7] != `{"id":"7","value":null}` ||
		!strings.Contains(lines[8], `"Theme":"dark"`) {
		t.Fatal(output.String())
	}
}
