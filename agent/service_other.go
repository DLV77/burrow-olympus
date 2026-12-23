//go:build !darwin && !windows

package main

import "fmt"

func service(exe string, _ Store, on bool) error {
	if on {
		fmt.Printf("Sharing is on. Keep this running (systemd, tmux or similar):\n  %s serve\n", exe)
	}
	return nil
}
