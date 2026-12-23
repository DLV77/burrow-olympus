package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// One browser this tool started.
type Session struct {
	Profile Profile
	dir     string
	cmd     *exec.Cmd
	done    chan struct{}
	ws      string // ws://127.0.0.1:<port>/devtools/browser/<id>
}

func stateOf(s Store, p Profile) string {
	dir, err := s.folder(p)
	if err != nil {
		return "locked"
	}
	switch lock, _ := readLock(dir); lock {
	case inUse:
		return "in use"
	case unknown:
		return "locked"
	}
	if _, err := os.Stat(dir); err != nil {
		return "new"
	}
	return "ready"
}

func findBrowser(custom string) (string, error) {
	known := []string{custom}
	if custom == "" {
		home, _ := os.UserHomeDir()
		switch runtime.GOOS {
		case "darwin":
			known = nil
			for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
				known = append(known, root+"/Google Chrome.app/Contents/MacOS/Google Chrome", root+"/Chromium.app/Contents/MacOS/Chromium")
			}
		case "windows":
			known = nil
			for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
				if root := os.Getenv(v); root != "" {
					known = append(known, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
				}
			}
		default:
			known = nil
			for _, n := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"} {
				if p, err := exec.LookPath(n); err == nil {
					known = append(known, p)
				}
			}
		}
	}
	for _, k := range known {
		if st, err := os.Stat(k); err == nil && !st.IsDir() {
			return k, nil
		}
	}
	return "", errors.New("Google Chrome is not installed")
}

func arguments(p Profile, dir string) []string {
	start := cleanURL(p.StartURL)
	if start == "" {
		start = "about:blank"
	}
	a := []string{"--user-data-dir=" + dir, "--remote-debugging-port=" + strconv.Itoa(p.Port), "--remote-debugging-address=127.0.0.1",
		"--profile-directory=Default", "--no-first-run", "--no-default-browser-check", "--disable-background-mode"}
	if os.Getenv("BURROW_HEADLESS") == "1" { // for servers without a screen, and for the tests
		a = append(a, "--headless=new")
	}
	return append(a, start)
}

var local = &http.Client{Timeout: 3 * time.Second}

func browserSocket(port int) (string, error) {
	r, err := local.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	var v struct {
		WS string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.WS == "" {
		return "", errors.New("the browser did not answer")
	}
	return v.WS, nil
}

// Opens a profile for automation and waits until the browser really answers.
func open(ctx context.Context, store Store, set Settings, p Profile) (*Session, error) {
	if p.Port < 1024 || p.Port > 65535 {
		return nil, fmt.Errorf("automation is off for %q; turn it on in the profile", p.Title)
	}
	dir, err := store.folder(p)
	if err != nil {
		return nil, err
	}
	if lock, _ := readLock(dir); lock == inUse {
		return nil, fmt.Errorf("%q is already open", p.Title)
	} else if lock == unknown {
		return nil, fmt.Errorf("%q is locked by another computer or an old lock file", p.Title)
	}
	// Somebody else's program on this port would otherwise be taken for our browser.
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p.Port))
	if err != nil {
		return nil, fmt.Errorf("port %d is used by another program", p.Port)
	}
	l.Close()
	browser, err := findBrowser(set.Browser)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := exec.Command(browser, arguments(p, dir)...)
	detach(c)
	if err := c.Start(); err != nil {
		return nil, err
	}
	s := &Session{Profile: p, dir: dir, cmd: c, done: make(chan struct{})}
	go func() { _ = c.Wait(); close(s.done) }()
	end := time.After(45 * time.Second)
	for {
		if ws, err := browserSocket(p.Port); err == nil {
			if lock, _ := readLock(dir); lock == inUse {
				s.ws = ws
				return s, nil
			}
		}
		select {
		case <-s.done:
			return nil, fmt.Errorf("%q closed before it was ready", p.Title)
		case <-ctx.Done():
			s.Close()
			return nil, ctx.Err()
		case <-end:
			s.Close()
			return nil, fmt.Errorf("%q did not open in time", p.Title)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *Session) Running() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// Asks the browser to quit, then asks once more the system's way. Never a forced kill.
func (s *Session) Close() error {
	if !s.Running() {
		return nil
	}
	if s.ws != "" {
		_ = quit(s.ws)
	}
	select {
	case <-s.done:
		return nil
	case <-time.After(10 * time.Second):
		softStop(s.cmd.Process.Pid)
	}
	select {
	case <-s.done:
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("%q is waiting for an answer in its window", s.Profile.Title)
	}
}

// Closes a browser an earlier run left open, only when it is proven to be this profile's.
func closeLeftOpen(store Store, p Profile) error {
	dir, err := store.folder(p)
	if err != nil {
		return err
	}
	if lock, _ := readLock(dir); lock == free {
		return nil
	}
	if ownerOf(dir, p.Port) == 0 {
		return fmt.Errorf("%q was opened by hand; it is yours to close", p.Title)
	}
	ws, err := browserSocket(p.Port)
	if err != nil {
		return err
	}
	_ = quit(ws)
	for i := 0; i < 50; i++ {
		if lock, _ := readLock(dir); lock == free {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("%q is still closing", p.Title)
}

// Sends the one DevTools command Browser.close over a minimal WebSocket client.
func quit(ws string) error {
	u, err := url.Parse(ws)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("tcp", u.Host, 3*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	key := make([]byte, 16)
	_, _ = rand.Read(key)
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		u.RequestURI(), u.Host, base64.StdEncoding.EncodeToString(key))
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		return errors.New("the browser refused the close request")
	}
	msg := []byte(`{"id":1,"method":"Browser.close"}`)
	mask := make([]byte, 4)
	_, _ = rand.Read(mask)
	frame := append([]byte{0x81, 0x80 | byte(len(msg))}, mask...)
	for i, b := range msg {
		frame = append(frame, b^mask[i%4])
	}
	if _, err := conn.Write(frame); err != nil {
		return err
	}
	var head [2]byte
	_ = binary.Read(r, binary.BigEndian, &head) // the answer, or the closed connection
	return nil
}
