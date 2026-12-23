package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// The same profiles.json the Mac and Windows apps use.

type Profile struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Group    string `json:"group,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Color    string `json:"color,omitempty"`
	StartURL string `json:"startUrl,omitempty"`
	// Set = agents and your other computers may use this profile.
	Port   int    `json:"port,omitempty"`
	Folder string `json:"folder,omitempty"`
}

type Settings struct {
	Version     int       `json:"version"`
	IdleMinutes *int      `json:"idleMinutes,omitempty"`
	Browser     string    `json:"browser,omitempty"`
	Share       bool      `json:"share,omitempty"`
	Profiles    []Profile `json:"profiles"`
}

func (s Settings) idle() int {
	if s.IdleMinutes == nil {
		return 5
	}
	return max(0, min(720, *s.IdleMinutes))
}

type Store struct{ home string }

func standardStore() Store {
	if h := os.Getenv("BURROW_OLYMPUS_HOME"); filepath.IsAbs(h) {
		return Store{h}
	}
	h, _ := os.UserHomeDir()
	return Store{filepath.Join(h, ".burrow-olympus")}
}

func (s Store) file() string { return filepath.Join(s.home, "profiles.json") }

// A missing file is an empty list; a damaged one is an error, never silently replaced.
func (s Store) load() (Settings, error) {
	out := Settings{Version: 1, Profiles: []Profile{}}
	raw, err := os.ReadFile(s.file())
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, errors.New("profiles.json is damaged; nothing was changed")
	}
	return out, nil
}

func (s Store) save(set Settings) error {
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.file() + ".new"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file())
}

var idShape = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// The profile's folder. The everyday browser's own folder is always refused.
func (s Store) folder(p Profile) (string, error) {
	if !idShape.MatchString(p.ID) {
		return "", errors.New("bad profile id")
	}
	if p.Folder == "" {
		return filepath.Join(s.home, "profiles", p.ID), nil
	}
	home, _ := os.UserHomeDir()
	dir := p.Folder
	if strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
		dir = filepath.Join(home, dir[2:])
	}
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return "", errors.New("bad profile folder")
	}
	real := dir
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		real = r
	}
	for _, e := range everyday(home) {
		if within(real, e) || within(dir, e) {
			return "", errors.New("this is the everyday browser's own folder; it is never used")
		}
	}
	return dir, nil
}

func everyday(home string) []string {
	var base string
	var names []string
	switch runtime.GOOS {
	case "darwin":
		base, names = filepath.Join(home, "Library", "Application Support"), []string{"Google/Chrome", "Chromium", "BraveSoftware", "Microsoft Edge"}
	case "windows":
		base, names = filepath.Join(home, "AppData", "Local"), []string{"Google/Chrome", "Chromium", "BraveSoftware", "Microsoft/Edge"}
	default:
		base, names = filepath.Join(home, ".config"), []string{"google-chrome", "chromium", "BraveSoftware", "microsoft-edge"}
	}
	for i, n := range names {
		names[i] = filepath.Join(base, filepath.FromSlash(n))
	}
	return names
}

func within(path, parent string) bool {
	p, q := strings.ToLower(path), strings.ToLower(parent)
	return p == q || strings.HasPrefix(p, q+string(filepath.Separator))
}

// Only http(s), so a profile file can never start a script or a local file.
func cleanURL(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	if !strings.Contains(t, "://") {
		t = "https://" + t
	}
	u, err := url.Parse(t)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

func (s Settings) find(id string) (Profile, error) {
	for _, p := range s.Profiles {
		if p.ID == id {
			return p, nil
		}
	}
	for _, p := range s.Profiles {
		if strings.EqualFold(p.Title, id) {
			return p, nil
		}
	}
	return Profile{}, errors.New("no profile named " + id)
}
