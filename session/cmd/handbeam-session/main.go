package main

import (
	"fmt"
	"os"

	"github.com/theborkfoundation/handbeam/session/internal/session"
)

func main() {
	root := session.NewRootCommand()
	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
