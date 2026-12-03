// Command operation-inventory-verify is a conditional comparison prototype.
// It does not authenticate inputs, evidence, or Git integration state.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"agentcommander/internal/operationinventory"
)

func read(path string) ([]byte, error) {
	f, err := openInput(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 8<<20 {
		return nil, fmt.Errorf("input too large")
	}
	return b, nil
}
func run() error {
	base := flag.String("base", "", "base inventory file")
	candidate := flag.String("candidate", "", "candidate inventory file")
	context := flag.String("context", "", "independently verified comparison context file")
	evidence := flag.String("evidence", "", "independently verified evidence file")
	flag.Parse()
	if flag.NArg() != 0 || *base == "" || *candidate == "" || *context == "" || *evidence == "" {
		return fmt.Errorf("all four input files are required")
	}
	b, err := read(*base)
	if err != nil {
		return err
	}
	c, err := read(*candidate)
	if err != nil {
		return err
	}
	x, err := read(*context)
	if err != nil {
		return err
	}
	ctx, err := operationinventory.DecodeContext(x)
	if err != nil {
		return err
	}
	x, err = read(*evidence)
	if err != nil {
		return err
	}
	ev, err := operationinventory.DecodeEvidence(x)
	if err != nil {
		return err
	}
	result, err := operationinventory.Verify(b, c, ctx, ev)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
