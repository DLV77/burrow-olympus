package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testStore(t *testing.T, ps ...Profile) Store {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Store{dir}
	if err := s.save(Settings{Version: 1, Profiles: ps}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStore(t *testing.T) {
	s := testStore(t, Profile{ID: "work", Title: "Work"})
	set, err := s.load()
	if err != nil || len(set.Profiles) != 1 || set.idle() != 5 {
		t.Fatal(set, err)
	}
	if _, err := set.find("WORK"); err != nil {
		t.Error("title should be found in any case")
	}
	_ = os.WriteFile(s.file(), []byte("{broken"), 0o600)
	if _, err := s.load(); err == nil {
		t.Error("a damaged file must be an error")
	}
	home, _ := os.UserHomeDir()
	for _, e := range everyday(home) {
		for _, dir := range []string{e, filepath.Join(e, "Default"), strings.ToUpper(e)} {
			if _, err := s.folder(Profile{ID: "x", Folder: dir}); err == nil {
				t.Error("the everyday browser must be refused:", dir)
			}
		}
	}
	for _, id := range []string{"", "../x", "A b", "x/y"} {
		if _, err := s.folder(Profile{ID: id}); err == nil {
			t.Error("bad id accepted:", id)
		}
	}
	for in, want := range map[string]string{"etsy.com": "https://etsy.com", "file:///etc/passwd": "", "javascript:alert(1)": "", " ": ""} {
		if got := cleanURL(in); got != want {
			t.Errorf("cleanURL(%q) = %q", in, got)
		}
	}
}

const statusJSON = `{"BackendState":"Running","Self":{"HostName":"mac","DNSName":"mac.tail.ts.net.","OS":"macOS","UserID":7,"TailscaleIPs":["100.64.0.1","fd7a::1"]},
"Peer":{"a":{"HostName":"pc","DNSName":"pc.tail.ts.net.","OS":"windows","UserID":7,"TailscaleIPs":["100.64.0.2"],"Online":true},
"b":{"HostName":"phone","DNSName":"phone.tail.ts.net.","OS":"iOS","UserID":7,"TailscaleIPs":["100.64.0.3"],"Online":true},
"c":{"HostName":"friend","DNSName":"friend.tail.ts.net.","OS":"windows","UserID":8,"TailscaleIPs":["100.64.0.4"],"Online":true},
"d":{"HostName":"server","DNSName":"server.tail.ts.net.","OS":"linux","UserID":7,"Tags":["tag:x"],"TailscaleIPs":["100.64.0.5"],"Online":true}}}`

func TestNetwork(t *testing.T) {
	n, err := readNetwork([]byte(statusJSON))
	if err != nil {
		t.Fatal(err)
	}
	c := n.computers()
	if len(c) != 1 || c[0].name() != "pc" {
		t.Error("only the person's own computers:", c)
	}
	if _, err := readNetwork([]byte(`{"BackendState":"Stopped"}`)); err == nil {
		t.Error("stopped Tailscale must be an error")
	}
}

func TestGuard(t *testing.T) {
	asked := 0
	g := newGuard(node{UserID: 7, TailscaleIPs: []string{"100.64.0.1"}})
	g.whois = func(a string) ([]byte, error) {
		asked++
		switch {
		case strings.HasPrefix(a, "100.64.0.2:"):
			return []byte(`{"Node":{},"UserProfile":{"ID":7}}`), nil
		case strings.HasPrefix(a, "100.64.0.4:"):
			return []byte(`{"Node":{},"UserProfile":{"ID":8}}`), nil
		case strings.HasPrefix(a, "100.64.0.5:"):
			return []byte(`{"Node":{"Tags":["tag:x"]},"UserProfile":{"ID":7}}`), nil
		}
		return nil, errors.New("unknown")
	}
	for addr, want := range map[string]bool{"100.64.0.1:5": true, "100.64.0.2:5": true, "100.64.0.4:5": false, "100.64.0.5:5": false, "192.168.1.9:5": false, "junk": false} {
		if g.allowed(addr) != want {
			t.Errorf("%s: want %v", addr, want)
		}
	}
	before := asked
	g.allowed("100.64.0.2:6")
	if asked != before {
		t.Error("the answer should be remembered for a minute")
	}
	if newGuard(node{UserID: 7, Tags: []string{"tag:x"}, TailscaleIPs: []string{"100.64.0.1"}}).allowed("100.64.0.1:5") {
		t.Error("a tagged computer shares with nobody")
	}
}

func TestDoor(t *testing.T) {
	store := testStore(t, Profile{ID: "shown", Title: "Shown", Port: 9390}, Profile{ID: "private", Title: "Private"})
	me := newGuard(node{UserID: 7, TailscaleIPs: []string{"127.0.0.1"}})
	stranger := newGuard(node{UserID: 7, TailscaleIPs: []string{"100.64.0.1"}})
	stranger.whois = func(string) ([]byte, error) { return []byte(`{"Node":{},"UserProfile":{"ID":8}}`), nil }
	ask := func(g *guard, method, path, body string, change func(*http.Request)) (int, string) {
		r := httptest.NewRequest(method, "http://100.64.0.1:9277"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("X-Burrow", "1")
		if change != nil {
			change(r)
		}
		w := httptest.NewRecorder()
		newServer(store, g, "100.64.0.1:9277", "mac").ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := ask(me, "GET", "/v1/profiles", "", nil); code != 200 || !strings.Contains(body, `"shown"`) || strings.Contains(body, "private") {
		t.Error("only automation profiles are listed:", code, body)
	}
	refused := map[string]func() (int, string){
		"another person":       func() (int, string) { return ask(stranger, "GET", "/v1/profiles", "", nil) },
		"another person's cdp": func() (int, string) { return ask(stranger, "GET", "/cdp/x/json", "", nil) },
		"a web page": func() (int, string) {
			return ask(me, "POST", "/v1/open", `{"id":"shown"}`, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
		},
		"a web page, no header": func() (int, string) {
			return ask(me, "GET", "/v1/profiles", "", func(r *http.Request) { r.Header.Del("X-Burrow") })
		},
		"a rebound site name": func() (int, string) {
			return ask(me, "GET", "/v1/profiles", "", func(r *http.Request) { r.Host = "evil.example:9277" })
		},
	}
	for who, try := range refused {
		if code, body := try(); code != 403 {
			t.Errorf("%s was let in: %d %s", who, code, body)
		}
	}
	if code, _ := ask(me, "GET", "/cdp/guess/json/version", "", nil); code != 404 {
		t.Error("a guessed secret must find nothing:", code)
	}
	if code, body := ask(me, "POST", "/v1/open", `{"id":"private"}`, nil); code != 409 || !strings.Contains(body, "no shared profile") {
		t.Error("automation off must stay closed:", code, body)
	}
}

func TestAnswers(t *testing.T) {
	old := remote
	defer func() { remote = old }()
	for cause, silent := range map[error]bool{os.ErrDeadlineExceeded: true, syscall.ECONNREFUSED: false} {
		remote = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, cause })}
		if err := call("127.0.0.1", "GET", "/", nil, time.Second, nil); err == nil || errors.Is(err, errSilent) != silent {
			t.Errorf("%v: %v", cause, err)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func talk(t *testing.T, store Store, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	m := &mcp{store: store, mine: map[string]opened{}}
	if err := m.run(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	d := json.NewDecoder(&out)
	for {
		var v map[string]any
		if err := d.Decode(&v); err == io.EOF {
			return got
		} else if err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
}

func TestMCP(t *testing.T) {
	got := talk(t, testStore(t), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"nope"}`, `nonsense`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"open_profile","arguments":{"profile":"ghost"}}}`)
	if len(got) != 5 {
		t.Fatal("five answers expected, a notification gets none:", len(got))
	}
	if got[0]["result"].(map[string]any)["protocolVersion"] != "2025-11-25" {
		t.Error("protocol version", got[0])
	}
	if n := len(got[1]["result"].(map[string]any)["tools"].([]any)); n != 3 {
		t.Error("tools:", n)
	}
	if got[2]["error"] == nil || got[3]["error"] == nil {
		t.Error("unknown method and bad JSON are errors")
	}
	if got[4]["result"].(map[string]any)["isError"] != true {
		t.Error("a missing profile is a tool error", got[4])
	}
}

// With a real browser: BURROW_LIVE=1 BURROW_HEADLESS=1 go test ./...
func TestLive(t *testing.T) {
	if os.Getenv("BURROW_LIVE") != "1" {
		t.Skip("BURROW_LIVE=1 runs it")
	}
	p := Profile{ID: "live", Title: "Live", Port: 9396}
	store := testStore(t, p)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	s := newServer(store, newGuard(node{UserID: 7, TailscaleIPs: []string{"127.0.0.1"}}), addr, "here")
	web := &http.Server{Handler: s}
	go web.Serve(l)
	defer web.Close()
	defer s.shutdown()

	got, err := s.openProfile(context.Background(), "live", false)
	if err != nil {
		t.Fatal(err)
	}
	set, _ := store.load()
	if _, err := open(context.Background(), store, set, p); err == nil {
		t.Error("a second opening must be refused")
	}
	if list, _ := s.list(); len(list) != 1 || !list[0].Open || list[0].State != "in use" {
		t.Error("the list should show it open:", list)
	}
	dir, _ := store.folder(p)
	if ownerOf(dir, p.Port) == 0 {
		t.Error("the owner should be proven from the command line")
	}
	if ownerOf(dir+"0", p.Port) != 0 || ownerOf(dir, p.Port+1) != 0 {
		t.Error("another folder or port is not ours")
	}
	r, err := http.Get("http://" + addr + got.Path + "/json/version")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(body), "ws://"+addr+got.WS) {
		t.Error("the address inside the answer should lead back here:", string(body))
	}
	s.sweep(5, time.Now().Add(4*time.Minute))
	if list, _ := s.list(); !list[0].Open {
		t.Error("closed too early")
	}
	// A whole WebSocket conversation through the door, ending in Browser.close.
	if err := quit("ws://" + addr + got.WS); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 75 && stateOf(store, p) != "ready"; i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if st := stateOf(store, p); st != "ready" {
		t.Error("should be free again:", st)
	}

	if _, err := s.openProfile(context.Background(), "live", false); err != nil {
		t.Fatal(err)
	}
	s.sweep(5, time.Now().Add(6*time.Minute))
	if st := stateOf(store, p); st != "ready" {
		t.Error("a profile no agent uses should close by itself:", st)
	}

	// An agent that opens a profile and disappears leaves nothing open.
	answers := talk(t, store, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open_profile","arguments":{"profile":"live"}}}`)
	if text, _ := json.Marshal(answers[0]); !strings.Contains(string(text), "wsEndpoint") {
		t.Error("no endpoint:", string(text))
	}
	if st := stateOf(store, p); st != "ready" {
		t.Error("the agent's browser should be closed with it:", st)
	}
}
