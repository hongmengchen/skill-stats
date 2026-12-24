package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

//go:embed security-rules.json
var bundledSecurityRules []byte

var defaultSecurityRules = func() []iocRule {
	rules, err := parseSecurityRules(bundledSecurityRules)
	if err != nil {
		panic(err)
	}
	return rules
}()

func parseSecurityRules(data []byte) ([]iocRule, error) {
	var pack struct {
		Version int `json:"version"`
		Rules   []struct {
			ID, Pattern, ScriptSeverity, DocSeverity, Category, Message, Recommendation string
		} `json:"rules"`
	}
	if json.Unmarshal(data, &pack) != nil || pack.Version != 1 || len(pack.Rules) == 0 || len(pack.Rules) > 128 {
		return nil, errors.New("IOC 规则文件格式无效")
	}
	validSeverity := func(level string) bool { return level == RiskInfo || level == RiskWarn || level == RiskBlock }
	ids := make(map[string]bool, len(pack.Rules))
	out := make([]iocRule, 0, len(pack.Rules))
	for i, row := range pack.Rules {
		if row.ID == "" || len(row.ID) > 64 || ids[row.ID] || row.Pattern == "" || len(row.Pattern) > 1024 ||
			!validSeverity(row.ScriptSeverity) || !validSeverity(row.DocSeverity) ||
			(row.Category != "ioc" && row.Category != "prompt") || row.Message == "" || len(row.Message) > 512 || len(row.Recommendation) > 512 {
			return nil, fmt.Errorf("第 %d 条 IOC 规则格式无效", i+1)
		}
		pattern, err := regexp.Compile(row.Pattern)
		if err != nil || pattern.MatchString("") {
			return nil, fmt.Errorf("第 %d 条 IOC 规则表达式无效", i+1)
		}
		ids[row.ID] = true
		out = append(out, iocRule{
			ID: row.ID, Pattern: pattern, ScriptSeverity: row.ScriptSeverity, DocSeverity: row.DocSeverity,
			Category: row.Category, Message: row.Message, Recommendation: row.Recommendation,
		})
	}
	return out, nil
}

func configuredSecurityRules() ([]iocRule, error) {
	settings, err := settingsFile()
	if err != nil {
		return defaultSecurityRules, err
	}
	file := filepath.Join(filepath.Dir(settings), "security-rules.json")
	if os.Getenv("HMCK_V2_ROOT") != "" {
		file, err = profileFile("security-rules.json")
		if err != nil {
			return defaultSecurityRules, err
		}
	}
	data, err := readSmallFile(file, 256<<10)
	if errors.Is(err, os.ErrNotExist) {
		return defaultSecurityRules, nil
	}
	if err != nil {
		return defaultSecurityRules, err
	}
	custom, err := parseSecurityRules(data)
	if err != nil {
		return defaultSecurityRules, err
	}
	rules := slices.Clone(defaultSecurityRules)
	for _, rule := range custom {
		if index := slices.IndexFunc(rules, func(bundled iocRule) bool { return bundled.ID == rule.ID }); index >= 0 {
			rules[index] = rule
		} else {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}
