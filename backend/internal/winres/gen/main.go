// Command gen writes the version resource of farm-llm.exe. The build runs it just
// before it compiles for Windows (Makefile and Dockerfile):
//
//	go run ./internal/winres/gen -version v1.2.3 -o cmd/farm-llm/rsrc_windows_amd64.syso
//
// The Go linker picks the file up by its place and name.
package main

import (
	"flag"
	"fmt"
	"os"

	"agent-farm/internal/winres"
)

func main() {
	version := flag.String("version", "dev", "version of the build (a git tag)")
	out := flag.String("o", "", "the .syso file to write")
	flag.Parse()
	b, err := winres.Syso(winres.Info{Company: "Agent Farm", Product: "Agent Farm", Description: "Agent Farm LLM node",
		Name: "farm-llm", License: "MIT License", Version: *version})
	if err == nil {
		err = os.WriteFile(*out, b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
