//go:build linux

package main

import (
	"os"
	"syscall"
)

func revision(_ *os.File, info os.FileInfo) fileRevision {
	stat := info.Sys().(*syscall.Stat_t)
	return fileRevision{Volume: uint64(stat.Dev), ID: stat.Ino, Changed: stat.Ctim.Nano(), Modified: info.ModTime().UnixNano(), Size: info.Size()}
}
