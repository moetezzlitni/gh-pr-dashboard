package main

import (
	"context"
	"fmt"
	"os"

	"github.com/moetezzlitni/gh-pr-dashboard/internal/app"
	"github.com/moetezzlitni/gh-pr-dashboard/internal/github"
)

func main() {
	ctx := context.Background()
	client, err := github.NewFromCLI(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gh-pr-dashboard:", err)
		os.Exit(1)
	}

	if err := app.Run(client); err != nil {
		fmt.Fprintln(os.Stderr, "gh-pr-dashboard:", err)
		os.Exit(1)
	}
}

