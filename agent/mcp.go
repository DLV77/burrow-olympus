package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// A Model Context Protocol server on standard input/output, so any agent that speaks MCP can use the profiles.
// Whatever an agent opened is closed when its session ends.

type opened struct {
	local  *Session
	remote *node
	id     string
}

type mcp struct {
	store Store
	mine  map[string]opened // "<computer>/<profile>"
}

type rpc struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

const mcpHelp = `Burrow gives you separate, signed-in Chrome profiles on this computer and on the person's other computers.
1. list_profiles shows what exists. 2. open_profile returns wsEndpoint (and cdpUrl): connect any DevTools client to it,
for example Playwright's chromium.connectOverCDP(wsEndpoint), and use the existing context: browser.contexts()[0].
3. close_profile when finished. If a site asks for a password, a code or a human check, stop and ask the person to do it.`

func tools() []map[string]any {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	target := map[string]any{"type": "object", "required": []string{"profile"}, "additionalProperties": false, "properties": map[string]any{
		"profile":  str("Profile id or title from list_profiles"),
		"computer": str("Computer name from list_profiles. Leave out for this computer"),
	}}
	return []map[string]any{
		{"name": "list_profiles", "description": "Chrome profiles agents may use, on this computer and the person's other computers, with their state.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
			"annotations": map[string]any{"readOnlyHint": true}},
		{"name": "open_profile", "description": "Open a profile in its own Chrome window and get its DevTools endpoint. Fails when it is already in use.", "inputSchema": target},
		{"name": "close_profile", "description": "Close a profile you opened. Its sign-ins stay saved.", "inputSchema": target},
	}
}

func (m *mcp) run(ctx context.Context, in io.Reader, out io.Writer) error {
	defer m.closeAll()
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		scan := bufio.NewScanner(in)
		scan.Buffer(make([]byte, 64<<10), 4<<20)
		for scan.Scan() {
			lines <- append([]byte(nil), scan.Bytes()...)
		}
	}()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for {
		select {
		case <-ctx.Done():
			return nil
		case line, more := <-lines:
			if !more {
				return nil
			}
			if len(line) == 0 {
				continue
			}
			var ask rpc
			if err := json.Unmarshal(line, &ask); err != nil {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "not JSON"}})
				continue
			}
			if len(ask.ID) == 0 { // a notification needs no answer
				continue
			}
			reply := map[string]any{"jsonrpc": "2.0", "id": ask.ID}
			if result, known := m.handle(ctx, ask); known {
				reply["result"] = result
			} else {
				reply["error"] = map[string]any{"code": -32601, "message": "unknown method " + ask.Method}
			}
			if err := enc.Encode(reply); err != nil {
				return err
			}
		}
	}
}

func (m *mcp) handle(ctx context.Context, ask rpc) (any, bool) {
	switch ask.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		_ = json.Unmarshal(ask.Params, &p)
		switch p.ProtocolVersion {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			p.ProtocolVersion = "2025-06-18"
		}
		return map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "burrow-olympus", "version": version}, "instructions": mcpHelp}, true
	case "ping":
		return map[string]any{}, true
	case "tools/list":
		return map[string]any{"tools": tools()}, true
	case "tools/call":
		var c struct {
			Name      string
			Arguments struct{ Profile, Computer string }
		}
		_ = json.Unmarshal(ask.Params, &c)
		var got any
		var err error
		switch c.Name {
		case "list_profiles":
			got, err = everything(m.store)
		case "open_profile":
			got, err = m.open(ctx, c.Arguments.Profile, c.Arguments.Computer)
		case "close_profile":
			got, err = map[string]bool{"closed": true}, m.close(c.Arguments.Profile, c.Arguments.Computer)
		default:
			return nil, false
		}
		if err != nil {
			return map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": err.Error()}}}, true
		}
		text, _ := json.MarshalIndent(got, "", "  ")
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}, true
	}
	return nil, false
}

type listed struct {
	Computer string          `json:"computer"`
	Profiles []RemoteProfile `json:"profiles"`
}

// Only profiles with automation on.
func everything(store Store) ([]listed, error) {
	here, err := newServer(store, nil, "", "").list()
	if err != nil {
		return nil, err
	}
	out := []listed{{"this computer", here}}
	for _, c := range lookAround(store).Computers {
		if c.Burrow {
			out = append(out, listed{c.Name, c.Profiles})
		}
	}
	return out, nil
}

func thisComputer(name string) bool { return name == "" || name == "this computer" }

func (m *mcp) open(ctx context.Context, id, computer string) (any, error) {
	if thisComputer(computer) {
		set, err := m.store.load()
		if err != nil {
			return nil, err
		}
		p, err := set.find(id)
		if err != nil {
			return nil, err
		}
		if had, ok := m.mine["/"+p.ID]; ok && had.local.Running() {
			return localEndpoint(had.local), nil
		}
		s, err := open(ctx, m.store, set, p)
		if err != nil {
			return nil, err
		}
		m.mine["/"+p.ID] = opened{local: s, id: p.ID}
		return localEndpoint(s), nil
	}
	n, err := findComputer(computer)
	if err != nil {
		return nil, err
	}
	got, err := openRemote(n, id, false)
	if err != nil {
		return nil, err
	}
	m.mine[n.name()+"/"+got.Profile] = opened{remote: &n, id: got.Profile}
	return got, nil
}

func localEndpoint(s *Session) Endpoint {
	return Endpoint{"this computer", s.Profile.ID, "http://127.0.0.1:" + itoa(s.Profile.Port), s.ws}
}

func (m *mcp) close(id, computer string) error {
	for key, o := range m.mine {
		same := o.id == id
		if !same && o.local != nil {
			same = o.local.Profile.Title == id
		}
		if !same || (o.remote == nil) != thisComputer(computer) || (o.remote != nil && o.remote.name() != computer) {
			continue
		}
		if err := o.shut(); err != nil {
			return err
		}
		delete(m.mine, key)
		return nil
	}
	if !thisComputer(computer) { // a title instead of an id
		n, err := findComputer(computer)
		if err != nil {
			return err
		}
		return closeRemote(n, id)
	}
	return errNotOpen
}

func (o opened) shut() error {
	if o.local != nil {
		return o.local.Close()
	}
	return closeRemote(*o.remote, o.id)
}

func (m *mcp) closeAll() {
	var wg sync.WaitGroup
	for _, o := range m.mine {
		wg.Add(1)
		go func(o opened) { defer wg.Done(); _ = o.shut() }(o)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(25 * time.Second):
	}
}
