// Command delegategen regenerates the Agents delegation adapter without the
// compiled service, MCP bridge, or the generated adapter itself.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"agentcommander/internal/agentsoperations/delegategen"
)

func main() {
	root := flag.String("repo", ".", "repository root")
	flag.Parse()
	files := map[string][]byte{}
	if err := delegategen.Generate(*root, files); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*root, delegategen.Output), files[delegategen.Output], 0644); err != nil {
		log.Fatal(err)
	}
}
