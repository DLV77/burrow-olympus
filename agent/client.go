package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Asking another computer.

type Computer struct {
	Name     string          `json:"name"`
	OS       string          `json:"os"`
	IP       string          `json:"ip"`
	Online   bool            `json:"online"`
	Burrow   bool            `json:"burrow"` // answered and lets us in
	Silent   bool            `json:"silent"` // no answer at all: a firewall on either side, or sharing is off
	Profiles []RemoteProfile `json:"profiles"`
}

type Network struct {
	Connected bool       `json:"connected"`
	Problem   string     `json:"problem,omitempty"`
	Name      string     `json:"name,omitempty"`
	Share     bool       `json:"share"`
	Computers []Computer `json:"computers"`
}

// Straight to the address, never through a system proxy.
var remote = &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 4 * time.Second}).DialContext}}

var errSilent = errors.New("the other computer did not answer; check that sharing is on there and that no firewall here holds back burrow")

func call(ip, method, path string, body any, wait time.Duration, out any) error {
	raw, _ := json.Marshal(body)
	r, err := http.NewRequest(method, "http://"+net.JoinHostPort(ip, strconv.Itoa(sharePort))+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	r.Header.Set("X-Burrow", "1")
	c := *remote
	c.Timeout = wait
	resp, err := c.Do(r)
	if err != nil {
		var slow net.Error
		if errors.As(err, &slow) && slow.Timeout() {
			return errSilent
		}
		return errors.New("the other computer is not sharing")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error != "" {
		return errors.New(e.Error)
	}
	return fmt.Errorf("the other computer refused (%d)", resp.StatusCode)
}

func lookAround(store Store) Network {
	set, _ := store.load()
	out := Network{Share: set.Share, Computers: []Computer{}}
	n, err := tailnet()
	if err != nil {
		out.Problem = err.Error()
		return out
	}
	out.Connected, out.Name = true, n.Self.name()
	nodes := n.computers()
	out.Computers = make([]Computer, len(nodes))
	var wg sync.WaitGroup
	for i, p := range nodes {
		out.Computers[i] = Computer{Name: p.name(), OS: p.OS, IP: p.ip4(), Online: p.Online, Profiles: []RemoteProfile{}}
		if !p.Online {
			continue
		}
		wg.Add(1)
		go func(c *Computer) {
			defer wg.Done()
			var got struct{ Profiles []RemoteProfile }
			if err := call(c.IP, "GET", "/v1/profiles", nil, 6*time.Second, &got); err != nil {
				c.Silent = errors.Is(err, errSilent)
			} else {
				c.Burrow = true
				if got.Profiles != nil {
					c.Profiles = got.Profiles
				}
			}
		}(&out.Computers[i])
	}
	wg.Wait()
	return out
}

func findComputer(name string) (node, error) {
	n, err := tailnet()
	if err != nil {
		return node{}, err
	}
	for _, p := range n.computers() {
		if strings.EqualFold(p.name(), name) || strings.EqualFold(p.HostName, name) || p.ip4() == name {
			return p, nil
		}
	}
	return node{}, errors.New("no computer of yours named " + name)
}

// What an agent needs to drive a browser.
type Endpoint struct {
	Computer string `json:"computer"`
	Profile  string `json:"profile"`
	CDP      string `json:"cdpUrl"`
	WS       string `json:"wsEndpoint"`
}

func openRemote(p node, id string, hold bool) (Endpoint, error) {
	var got Opened
	if err := call(p.ip4(), "POST", "/v1/open", map[string]any{"id": id, "hold": hold}, 60*time.Second, &got); err != nil {
		return Endpoint{}, err
	}
	base := net.JoinHostPort(p.ip4(), strconv.Itoa(sharePort))
	return Endpoint{p.name(), got.ID, "http://" + base + got.Path, "ws://" + base + got.WS}, nil
}

func closeRemote(p node, id string) error {
	var got map[string]bool
	return call(p.ip4(), "POST", "/v1/close", map[string]any{"id": id}, 40*time.Second, &got)
}
