package main

import (
	"context"
	"fmt"
	"os"

	"github.com/machinly/tdx-go/internal/workerapp"
	"github.com/machinly/tdx-go/tdx"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		_, _ = fmt.Printf("tdx-worker %s (TDX V%s, tqcenter %s)\n", tdx.Version, tdx.TDXTerminalVersion, tdx.TQCenterVersion)
		return
	}
	if err := workerapp.Run(context.Background(), os.Stdin, os.Stdout, nil); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
