package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/vindhyadatascience/vmup/internal/selfupdate"
)

// runUpdate implements `vmup update` and returns the process exit code.
func runUpdate(args []string) int {
	checkOnly := false
	for _, a := range args {
		switch a {
		case "--check":
			checkOnly = true
		case "-h", "--help":
			fmt.Println("Usage:")
			fmt.Println("  vmup update           Download and install the latest release")
			fmt.Println("  vmup update --check   Report whether an update is available")
			fmt.Println("\nSet " + selfupdate.EnvDisable + " to any value to disable update checks.")
			return 0
		default:
			fmt.Fprintf(os.Stderr, "Unknown option %q for 'vmup update'.\n", a)
			return 2
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if checkOnly {
		res, err := selfupdate.Check(ctx, version, true)
		switch {
		case errors.Is(err, selfupdate.ErrDisabled):
			fmt.Printf("Update checks are disabled by %s.\n", selfupdate.EnvDisable)
			return 0
		case errors.Is(err, selfupdate.ErrNotARelease):
			fmt.Printf("vmup %s is a local build, so there is nothing to update to.\n", version)
			return 0
		case err != nil:
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		if !res.Available {
			fmt.Printf("vmup %s is up to date.\n", selfupdate.NormalizeVersion(version))
			return 0
		}
		fmt.Printf("vmup %s is available (you have %s).\n\nRun 'vmup update' to install it.\n",
			selfupdate.NormalizeVersion(res.Latest), selfupdate.NormalizeVersion(version))
		return 0
	}

	fmt.Println("Checking for updates...")
	res, err := selfupdate.Update(ctx, version)
	switch {
	case errors.Is(err, selfupdate.ErrUpToDate):
		fmt.Printf("vmup %s is already up to date.\n", selfupdate.NormalizeVersion(version))
		return 0
	case err != nil:
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	fmt.Printf("Updated to vmup %s.\n", res.Version)
	return 0
}
