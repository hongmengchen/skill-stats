//go:build ignore

// Materialize the exact same stylesheet for Wails and the portable HD plugin.
package main

import (
	"log"
	"os"

	"github.com/hongmengchen/harness-core/theme"
)

func main() {
	if err := os.WriteFile("web/theme.css", []byte(theme.CSS), 0644); err != nil {
		log.Fatal(err)
	}
}
