//go:build !plugin

package main

import (
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// CopyText is called only after the user selects the copy action.
func (t *Tracker) CopyText(text string) error {
	if len(text) > 1024*1024 {
		return errors.New("复制内容过大")
	}
	app := application.Get()
	if app == nil || !app.Clipboard.SetText(text) {
		return errors.New("无法写入剪贴板")
	}
	return nil
}
