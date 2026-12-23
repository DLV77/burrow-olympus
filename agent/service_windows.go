package main

import (
	"os/exec"
	"path/filepath"
)

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

// Starts with the person's own sign-in, without a console window. Turning it off lets the running one end by itself.
func service(exe string, _ Store, on bool) error {
	if !on {
		c := exec.Command("reg", "delete", runKey, "/v", "BurrowOlympusShare", "/f")
		hidden(c)
		_ = c.Run() // not there = nothing to remove
		return nil
	}
	app := filepath.Join(filepath.Dir(exe), "BurrowOlympus.exe")
	c := exec.Command("reg", "add", runKey, "/v", "BurrowOlympusShare", "/t", "REG_SZ", "/d", `"`+app+`" --share-service`, "/f")
	hidden(c)
	if err := c.Run(); err != nil {
		return err
	}
	s := exec.Command(exe, "serve")
	hidden(s)
	return s.Start()
}
