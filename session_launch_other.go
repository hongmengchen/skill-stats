//go:build !plugin && !windows

package main

import "errors"

func sessionsExecutable() string { return "" }
func launchSession(string, string, string) error {
	return errors.New("此平台暂不支持独立应用跳转")
}
