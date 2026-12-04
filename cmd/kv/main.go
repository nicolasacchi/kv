package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/nicolasacchi/kv/internal/commands"
	"github.com/nicolasacchi/kv/internal/output"
)

var version = "dev"

func main() {
	commands.SetVersion(version)
	if err := commands.Execute(); err != nil {
		if errors.Is(err, client.ErrDryRun) {
			return // preview already printed; exit 0
		}
		var apiErr *client.APIError
		if errors.As(err, &apiErr) {
			if apiErr.Kind != "truncated" { // partial rows already on stdout; keep it one JSON value
				output.PrintError(apiErr.Error(), apiErr.StatusCode)
			}
			fmt.Fprintln(os.Stderr, "Error:", apiErr.Error())
			if apiErr.Hint != "" {
				fmt.Fprintln(os.Stderr, "Hint:", apiErr.Hint)
			}
			os.Exit(apiErr.ExitCode())
		}
		output.PrintError(err.Error(), 0)
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
