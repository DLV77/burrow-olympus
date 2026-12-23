package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const sharePort = 9277

type RemoteProfile struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Group string `json:"group,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
	State string `json:"state"`
	// Opened through Burrow, so it can also be closed from here.
	Open bool `json:"open"`
}

type Opened struct {
	ID   string `json:"id"`
	Path string `json:"path"` // /cdp/<secret>
	WS   string `json:"ws"`   // /cdp/<secret>/devtools/browser/<id>
}

type held struct {
	s      *Session
	secret string
	hold   bool // opened for a person: only a person closes it
	live   int  // connected agents right now
	last   time.Time
}

// What other computers of the same person can ask of this one.
type server struct {
	store Store
	guard *guard
	addr  string // <tailscale ip>:9277
	name  string
	mu    sync.Mutex
	open  map[string]*held
	busy  sync.Mutex // one open or close at a time
}

func newServer(store Store, g *guard, addr, name string) *server {
	return &server{store: store, guard: g, addr: addr, name: name, open: map[string]*held{}}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A web page can never use this: pages send Origin, or carry a site's name in Host.
	if r.Header.Get("Origin") != "" || r.Host != s.addr || !s.guard.allowed(r.RemoteAddr) {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/cdp/") {
		s.pass(w, r)
		return
	}
	if r.Header.Get("X-Burrow") != "1" {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/profiles":
		list, err := s.list()
		answer(w, map[string]any{"computer": s.name, "profiles": list}, err)
	case "POST /v1/open", "POST /v1/close":
		var ask struct {
			ID   string `json:"id"`
			Hold bool   `json:"hold"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&ask); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/v1/open" {
			got, err := s.openProfile(r.Context(), ask.ID, ask.Hold)
			answer(w, got, err)
		} else {
			answer(w, map[string]bool{"closed": true}, s.closeProfile(ask.ID))
		}
	default:
		http.NotFound(w, r)
	}
}

func answer(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		v = map[string]string{"error": err.Error()}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func (s *server) list() ([]RemoteProfile, error) {
	set, err := s.store.load()
	if err != nil {
		return nil, err
	}
	out := []RemoteProfile{}
	for _, p := range set.Profiles {
		if p.Port == 0 { // automation off = invisible to other computers
			continue
		}
		s.mu.Lock()
		h := s.open[p.ID]
		mine := h != nil && h.s.Running()
		s.mu.Unlock()
		out = append(out, RemoteProfile{p.ID, p.Title, p.Group, p.Icon, p.Color, stateOf(s.store, p), mine})
	}
	return out, nil
}

func (s *server) openProfile(ctx context.Context, id string, hold bool) (*Opened, error) {
	s.busy.Lock()
	defer s.busy.Unlock()
	set, err := s.store.load()
	if err != nil {
		return nil, err
	}
	p, err := set.find(id)
	if err != nil || p.Port == 0 {
		return nil, errors.New("no shared profile named " + id)
	}
	s.mu.Lock()
	h := s.open[p.ID]
	s.mu.Unlock()
	if h == nil || !h.s.Running() {
		got, err := open(ctx, s.store, set, p)
		if err != nil {
			return nil, err
		}
		secret := make([]byte, 24)
		if _, err := rand.Read(secret); err != nil {
			_ = got.Close()
			return nil, err
		}
		h = &held{s: got, secret: hex.EncodeToString(secret)}
	}
	s.mu.Lock()
	h.hold = h.hold || hold
	h.last = time.Now()
	s.open[p.ID] = h
	s.mu.Unlock()
	path := "/cdp/" + h.secret
	return &Opened{ID: p.ID, Path: path, WS: path + h.s.ws[strings.Index(h.s.ws, "/devtools/"):]}, nil
}

func (s *server) closeProfile(id string) error {
	s.busy.Lock()
	defer s.busy.Unlock()
	set, err := s.store.load()
	if err != nil {
		return err
	}
	p, err := set.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	h := s.open[p.ID]
	s.mu.Unlock()
	if h == nil {
		return fmt.Errorf("%q was not opened through Burrow", p.Title)
	}
	if err := h.s.Close(); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.open, p.ID)
	s.mu.Unlock()
	return nil
}

// Passes an agent's DevTools connection to our own browser. The secret in the path is made anew for each opening.
func (s *server) pass(w http.ResponseWriter, r *http.Request) {
	secret, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/cdp/"), "/")
	var h *held
	s.mu.Lock()
	for _, x := range s.open {
		if x.secret == secret && x.s.Running() {
			h = x
			h.live++
			h.last = time.Now()
		}
	}
	s.mu.Unlock()
	if h == nil {
		http.NotFound(w, r)
		return
	}
	defer func() {
		s.mu.Lock()
		h.live--
		h.last = time.Now()
		s.mu.Unlock()
	}()
	inside := "127.0.0.1:" + strconv.Itoa(h.s.Profile.Port)
	proxy := httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", inside, inside
			p.Out.URL.Path, p.Out.URL.RawPath = "/"+rest, ""
		},
		ModifyResponse: func(resp *http.Response) error {
			if !strings.HasPrefix(rest, "json") {
				return nil
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
			resp.Body.Close()
			if err != nil {
				return err
			}
			body = bytes.ReplaceAll(body, []byte(inside), []byte(s.addr+"/cdp/"+secret))
			resp.Body = io.NopCloser(bytes.NewReader(body))
			resp.ContentLength = int64(len(body))
			resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
			return nil
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	proxy.ServeHTTP(w, r)
}

// Closes what agents left behind.
func (s *server) sweep(idleMinutes int, now time.Time) {
	if idleMinutes == 0 {
		return
	}
	var late []string
	s.mu.Lock()
	for id, h := range s.open {
		if !h.s.Running() {
			delete(s.open, id)
		} else if !h.hold && h.live == 0 && now.Sub(h.last) > time.Duration(idleMinutes)*time.Minute {
			late = append(late, id)
		}
	}
	s.mu.Unlock()
	for _, id := range late {
		log.Printf("closing %s: no agent for %d minutes", id, idleMinutes)
		if err := s.closeProfile(id); err != nil {
			log.Print(err)
		}
	}
}

func (s *server) shutdown() {
	s.mu.Lock()
	var mine []*held
	for _, h := range s.open {
		if !h.hold {
			mine = append(mine, h)
		}
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, h := range mine {
		wg.Add(1)
		go func(h *held) { defer wg.Done(); _ = h.s.Close() }(h)
	}
	wg.Wait()
}

// Runs until sharing is turned off. Waits quietly while Tailscale is away, and follows a changed address.
func serve(store Store) error {
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	said := ""
	for {
		set, err := store.load()
		if err == nil && !set.Share {
			return nil
		}
		n, err := tailnet()
		if err == nil && len(n.Self.Tags) > 0 {
			err = errors.New("this computer is signed in to Tailscale as a tagged server, not as a person")
		}
		if err == nil {
			said = ""
			err = serveOn(stop, store, n.Self)
			if err == nil {
				return nil
			}
		}
		if err.Error() != said {
			said = err.Error()
			log.Print(said)
		}
		select {
		case <-stop.Done():
			return nil
		case <-time.After(10 * time.Second):
		}
	}
}

// nil = asked to stop; an error = try again.
func serveOn(stop context.Context, store Store, self node) error {
	addr := net.JoinHostPort(self.ip4(), strconv.Itoa(sharePort))
	l, err := net.Listen("tcp", addr)
	if err != nil {
		if c, e := net.DialTimeout("tcp", addr, time.Second); e == nil { // already sharing
			c.Close()
			return nil
		}
		return err
	}
	s := newServer(store, newGuard(self), addr, self.name())
	web := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- web.Serve(l) }()
	log.Printf("sharing on %s", addr)
	defer func() { web.Close(); s.shutdown() }()
	for turn := 1; ; turn++ {
		select {
		case <-stop.Done():
			return nil
		case err := <-failed:
			return err
		case <-time.After(5 * time.Second):
		}
		set, err := store.load()
		if err != nil {
			continue
		}
		if !set.Share {
			return nil
		}
		s.sweep(set.idle(), time.Now())
		if turn%12 == 0 {
			if n, err := tailnet(); err == nil && n.Self.ip4() != self.ip4() {
				return errors.New("the Tailscale address changed")
			}
		}
	}
}
