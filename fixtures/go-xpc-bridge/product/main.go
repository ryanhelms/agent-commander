package main

import (
	"context"
	"fmt"
	"os"

	"agentcommander/internal/brokertransport"
)

func main() {
	if err := brokertransport.Probe(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "diagnostic unavailable")
		os.Exit(1)
	}
	fmt.Println("diagnostic complete")
}
