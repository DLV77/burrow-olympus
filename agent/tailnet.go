package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// Everything about the private network comes from the tailscale command already on the computer.

type node struct {
	HostName     string
	DNSName      string
	OS           string
	UserID       int64
	TailscaleIPs []string
	Online       bool
	Tags         []string
}

func (n node) name() string {
	if first, _, _ := strings.Cut(n.DNSName, "."); first != "" {
		return first
	}
	return n.HostName
}

func (n node) ip4() string {
	for _, ip := range n.TailscaleIPs {
		if p := net.ParseIP(ip); p != nil && p.To4() != nil {
			return ip
		}
	}
	return ""
}

type network struct {
	BackendState string
	Self         node
	Peer         map[string]node
}

func tailscaleTool() (string, error) {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/usr/local/bin/tailscale", "/opt/homebrew/bin/tailscale", "/usr/bin/tailscale",
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale", `C:\Program Files\Tailscale\tailscale.exe`} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("Tailscale is not installed")
}

func tailscale(args ...string) ([]byte, error) {
	tool, err := tailscaleTool()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, tool, args...)
	c.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	hidden(c)
	return c.Output()
}

func readNetwork(raw []byte) (network, error) {
	var n network
	if err := json.Unmarshal(raw, &n); err != nil {
		return n, errors.New("Tailscale gave no readable answer")
	}
	if n.BackendState != "Running" || n.Self.ip4() == "" {
		return n, errors.New("Tailscale is not connected")
	}
	return n, nil
}

func tailnet() (network, error) {
	raw, err := tailscale("status", "--json")
	if err != nil && len(raw) == 0 {
		if _, e := tailscaleTool(); e != nil {
			return network{}, e
		}
		return network{}, errors.New("Tailscale is not running")
	}
	return readNetwork(raw)
}

// Your other computers: same signed-in person, not a tagged server, something Burrow can run on.
func (n network) computers() []node {
	var out []node
	for _, p := range n.Peer {
		switch p.OS {
		case "macOS", "windows", "linux":
			if p.UserID == n.Self.UserID && len(p.Tags) == 0 && p.ip4() != "" {
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name() < out[j].name() })
	return out
}

// Who is behind an address, asked from Tailscale itself. Only the same person's own devices pass.
type guard struct {
	mu    sync.Mutex
	self  node
	seen  map[string]verdict
	whois func(addr string) ([]byte, error)
}
type verdict struct {
	ok bool
	at time.Time
}

func newGuard(self node) *guard {
	return &guard{self: self, seen: map[string]verdict{}, whois: func(a string) ([]byte, error) { return tailscale("whois", "--json", a) }}
}

func (g *guard) allowed(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil || len(g.self.Tags) > 0 || g.self.UserID == 0 {
		return false
	}
	if host == g.self.ip4() {
		return true
	}
	g.mu.Lock()
	v, ok := g.seen[host]
	g.mu.Unlock()
	if ok && time.Since(v.at) < time.Minute {
		return v.ok
	}
	v = verdict{ok: false, at: time.Now()}
	if raw, err := g.whois(remote); err == nil {
		var who struct {
			Node        struct{ Tags []string }
			UserProfile struct{ ID int64 }
		}
		v.ok = json.Unmarshal(raw, &who) == nil && who.UserProfile.ID == g.self.UserID && len(who.Node.Tags) == 0
	}
	g.mu.Lock()
	g.seen[host] = v
	g.mu.Unlock()
	return v.ok
}
