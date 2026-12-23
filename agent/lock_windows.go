//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	free = iota
	inUse
	unknown
)

// Chrome on Windows holds <folder>\lockfile open, without sharing, for as long as it runs.
func readLock(dir string) (int, int) {
	f, err := os.OpenFile(filepath.Join(dir, "lockfile"), os.O_RDWR, 0)
	if err == nil {
		f.Close()
		return free, 0
	}
	if errors.Is(err, os.ErrNotExist) {
		return free, 0
	}
	const sharing = syscall.Errno(32)
	if errors.Is(err, sharing) || errors.Is(err, os.ErrPermission) {
		return inUse, 0
	}
	return unknown, 0
}

// The browser that runs on this folder with this port, proven by its own command line. 0 = none.
func ownerOf(dir string, port int) int {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		`[Console]::OutputEncoding=[Text.Encoding]::UTF8; Get-CimInstance Win32_Process -Filter "Name='chrome.exe'" | Where-Object {$_.CommandLine -and $_.CommandLine -notmatch '--type='} | ForEach-Object {"$($_.ProcessId)|$($_.CommandLine)"}`)
	hidden(c)
	out, err := c.Output()
	if err != nil {
		return 0
	}
	want := strings.ToLower("--user-data-dir=" + dir + " ")
	flag := "--remote-debugging-port=" + strconv.Itoa(port) + " "
	for _, line := range strings.Split(string(out), "\n") {
		pid, cmd, ok := strings.Cut(strings.TrimSpace(line), "|")
		cmd = strings.ToLower(strings.ReplaceAll(cmd, `"`, "")) + " "
		if ok && strings.Contains(cmd, want) && strings.Contains(cmd, flag) {
			n, _ := strconv.Atoi(pid)
			return n
		}
	}
	return 0
}

// Without /F: asks the windows to close, like the X button.
func softStop(pid int) {
	c := exec.Command("taskkill", "/PID", strconv.Itoa(pid))
	hidden(c)
	_ = c.Run()
}

func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} } // CREATE_NEW_PROCESS_GROUP
func hidden(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
