package main

import (
	"os"
	"testing"

	"github.com/hongmengchen/harness-core/theme"
)

func TestDesktopTheme(t *testing.T) {
	css, err := os.ReadFile("web/theme.css")
	if err != nil {
		t.Fatal(err)
	}
	if string(css) != theme.CSS {
		t.Fatal("desktop theme differs from Harness Core, run go generate .")
	}
}
