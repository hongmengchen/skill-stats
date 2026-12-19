//go:build !plugin

package main

import (
	"errors"
	"regexp"
)

var validStandaloneSession = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (t *Tracker) SessionsAvailable() bool { return sessionsExecutable() != "" }

func (t *Tracker) OpenSession(filter Filter, skill string, index int) error {
	rows := t.GetHistory(filter, skill)
	if index < 0 || index >= len(rows) || !validStandaloneSession.MatchString(rows[index].session) {
		return errors.New("会话已变化，请刷新后重试")
	}
	agents := map[string]string{codex: "codex", claude: "claude", antigravity: "antigravity"}
	agent := agents[rows[index].Agent]
	if agent == "" {
		return errors.New("不支持的会话来源")
	}
	exe := sessionsExecutable()
	if exe == "" {
		return errors.New("请先安装并更新 Harness Sessions")
	}
	return launchSession(exe, agent, rows[index].session)
}
