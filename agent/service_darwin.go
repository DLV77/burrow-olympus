package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

const label = "io.github.burrow-olympus.share"

func esc(s string) string { var b bytes.Buffer; _ = xml.EscapeText(&b, []byte(s)); return b.String() }

// A launch agent in the person's own session, where Chrome can reach the Keychain and keep sign-ins.
func service(exe string, store Store, on bool) error {
	home, _ := os.UserHomeDir()
	file := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	domain := "gui/" + strconv.Itoa(os.Getuid())
	_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
	if !on {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	env := ""
	if h := os.Getenv("BURROW_OLYMPUS_HOME"); h != "" {
		env = "<key>EnvironmentVariables</key><dict><key>BURROW_OLYMPUS_HOME</key><string>" + esc(h) + "</string></dict>\n"
	}
	text := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>serve</string></array>
%s<key>LimitLoadToSessionType</key><string>Aqua</string>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ProcessType</key><string>Interactive</string>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, label, esc(exe), env, esc(filepath.Join(store.home, "share.log")))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		return err
	}
	var err error
	for i := 0; i < 5; i++ { // the old one may still be leaving
		if err = exec.Command("launchctl", "bootstrap", domain, file).Run(); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}
