//go:build !windows && !linux && !darwin

package main

import "os"

// Without a reliable change counter use the content digest.
func revision(*os.File, os.FileInfo) fileRevision { return fileRevision{} }
