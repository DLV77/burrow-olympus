//go:build !windows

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

// Chrome marks a folder in use with a link named SingletonLock → "<host>-<pid>".
func readLock(dir string) (int, int) {
	link := filepath.Join(dir, "SingletonLock")
	raw, err := os.Readlink(link)
	if err != nil {
		if _, e := os.Lstat(link); errors.Is(e, os.ErrNotExist) {
			return free, 0
		}
		return unknown, 0
	}
	host, _ := os.Hostname()
	at := strings.LastIndex(raw, "-")
	if at < 0 || raw[:at] != host {
		return unknown, 0
	}
	pid, err := strconv.Atoi(raw[at+1:])
	if err != nil || pid < 2 {
		return unknown, 0
	}
	if e := syscall.Kill(pid, 0); e == nil || errors.Is(e, syscall.EPERM) {
		return inUse, pid
	}
	return free, 0
}

// The browser that runs on this folder with this port, proven by its own command line. 0 = none.
func ownerOf(dir string, port int) int {
	state, pid := readLock(dir)
	if state != inUse {
		return 0
	}
	out, err := exec.Command("ps", "-ww", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	line := " " + strings.TrimSpace(string(out)) + " "
	if err != nil || !strings.Contains(line, " --user-data-dir="+dir+" ") || !strings.Contains(line, " --remote-debugging-port="+strconv.Itoa(port)+" ") {
		return 0
	}
	return pid
}

func softStop(pid int) { _ = syscall.Kill(pid, syscall.SIGTERM) }

// Chrome gets its own process group, so Ctrl-C in a terminal reaches this tool first and Chrome is closed properly.
func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func hidden(c *exec.Cmd) {}
