package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecurityRuleDataIsReloadedForEveryAudit(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HMCK_V2_ROOT", root)
	dir := filepath.Join(root, "skill-stats")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	set := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "security-rules.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fixture := t.TempDir()
	if err := os.WriteFile(filepath.Join(fixture, "sample.js"), []byte("review_marker_example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	set(`{"version":1,"rules":[{"id":"fixture-rule","pattern":"review_marker_example","scriptSeverity":"block","docSeverity":"info","category":"ioc","message":"Synthetic match"}]}`)
	rules, err := configuredSecurityRules()
	if err != nil {
		t.Fatal(err)
	}
	findings, risk := auditDirectory(fixture, 5, rules)
	if risk != RiskBlock || len(findings) != 1 || findings[0].Rule != "fixture-rule" {
		t.Fatal("the local rule did not affect the scan")
	}
	set(`{"version":1,"rules":[{"id":"fixture-rule","pattern":"["}]}`)
	rules, err = configuredSecurityRules()
	if err == nil || len(rules) != len(defaultSecurityRules) {
		t.Fatal("an invalid rule pack must fall back as a whole")
	}
	if _, risk := auditDirectory(fixture, 5, rules); risk != RiskClean {
		t.Fatal("the old local rule must not linger after a failed reload")
	}
}
