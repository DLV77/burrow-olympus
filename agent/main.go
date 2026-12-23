// burrow: separate Chrome profiles for people and AI agents, on this computer and on your other computers.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
)

var version = "dev" // set by the build

var errNotOpen = errors.New("this profile is not open")

func itoa(n int) string { return strconv.Itoa(n) }

const usage = `burrow: separate Chrome profiles for people and AI agents

  burrow list                               profiles agents may use, on all your computers
  burrow open  <profile> [--on <computer>]  open it and print its DevTools endpoint
  burrow close <profile> [--on <computer>]
  burrow run   <profile> [--on <computer>] -- <command> ...
                                            open, run the command with BURROW_CDP_URL and
                                            BURROW_WS_ENDPOINT set, close when it ends
  burrow mcp                                MCP server for AI agents (standard input/output)
  burrow share on|off                       let your other Tailscale computers in, or not
  burrow serve                              the sharing service itself (runs while sharing is on)
  burrow computers                          what Tailscale sees, as JSON
  burrow version
`

func main() {
	if err := command(os.Args[1:]); err != nil {
		var code *exec.ExitError
		if errors.As(err, &code) {
			os.Exit(code.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "burrow:", err)
		os.Exit(1)
	}
}

func command(args []string) error {
	store := standardStore()
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	verb, rest := args[0], args[1:]
	var after []string
	for i, a := range rest {
		if a == "--" {
			rest, after = rest[:i], rest[i+1:]
			break
		}
	}
	var names []string
	on := ""
	for i := 0; i < len(rest); i++ {
		if rest[i] == "--on" && i+1 < len(rest) {
			on = rest[i+1]
			i++
		} else {
			names = append(names, rest[i])
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch {
	case verb == "version" || verb == "--version":
		fmt.Println(version)
	case verb == "mcp":
		return (&mcp{store: store, mine: map[string]opened{}}).run(ctx, os.Stdin, os.Stdout)
	case verb == "serve":
		return serve(store)
	case verb == "computers":
		return print(lookAround(store))
	case verb == "list":
		all, err := everything(store)
		if err != nil {
			return err
		}
		for _, c := range all {
			fmt.Println(c.Computer)
			for _, p := range c.Profiles {
				fmt.Printf("  %-24s %-8s %s\n", p.ID, p.State, p.Title)
			}
		}
	case verb == "share" && len(names) == 1 && (names[0] == "on" || names[0] == "off"):
		return share(store, names[0] == "on")
	case verb == "open" && len(names) == 1:
		if on != "" {
			n, err := findComputer(on)
			if err != nil {
				return err
			}
			got, err := openRemote(n, names[0], true)
			if err != nil {
				return err
			}
			return print(got)
		}
		s, err := openHere(ctx, store, names[0])
		if err != nil {
			return err
		}
		return print(localEndpoint(s))
	case verb == "close" && len(names) == 1:
		if on != "" {
			n, err := findComputer(on)
			if err != nil {
				return err
			}
			return closeRemote(n, names[0])
		}
		set, err := store.load()
		if err != nil {
			return err
		}
		p, err := set.find(names[0])
		if err != nil {
			return err
		}
		return closeLeftOpen(store, p)
	case verb == "run" && len(names) == 1 && len(after) > 0:
		return runWith(ctx, store, names[0], on, after)
	default:
		fmt.Fprint(os.Stderr, usage)
		return errors.New("unknown command")
	}
	return nil
}

func print(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

func openHere(ctx context.Context, store Store, id string) (*Session, error) {
	set, err := store.load()
	if err != nil {
		return nil, err
	}
	p, err := set.find(id)
	if err != nil {
		return nil, err
	}
	return open(ctx, store, set, p)
}

func runWith(ctx context.Context, store Store, id, on string, args []string) error {
	var at Endpoint
	if on != "" {
		n, err := findComputer(on)
		if err != nil {
			return err
		}
		if at, err = openRemote(n, id, false); err != nil {
			return err
		}
		defer closeRemote(n, at.Profile)
	} else {
		s, err := openHere(ctx, store, id)
		if err != nil {
			return err
		}
		defer s.Close()
		at = localEndpoint(s)
	}
	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), "BURROW_CDP_URL="+at.CDP, "BURROW_WS_ENDPOINT="+at.WS)
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		softStop(c.Process.Pid)
		<-done
		return errors.New("stopped")
	}
}

func share(store Store, on bool) error {
	set, err := store.load()
	if err != nil {
		return err
	}
	if on {
		n, err := tailnet()
		if err != nil {
			return err
		}
		if len(n.Self.Tags) > 0 {
			return errors.New("this computer is signed in to Tailscale as a tagged server, not as a person")
		}
	}
	set.Share = on
	if err := store.save(set); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.Contains(exe, "AppTranslocation") {
		return errors.New("move the app to Applications first")
	}
	return service(exe, store, on)
}
