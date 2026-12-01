// Package source is where transcripts come from: this machine, a mounted
// folder, or another machine over SSH (mirrored locally; see sync.go).
package source

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
)

const (
	Local  = "local"
	Folder = "path"
	SSH    = "ssh"
)

type Source struct {
	Name string
	Kind string
	Root string // local directory holding the transcripts (the mirror, for SSH)

	Host, RemoteRoot string // SSH only
	Port             int

	mirror sync.RWMutex // write-held while a sync updates the mirror

	mu        sync.Mutex
	home      string
	homeFixed bool
	err       string
	lastSync  float64
	syncing   bool
	states    map[string]models.State // SSH: remote path -> state, from the last sync
	paths     map[string]bool         // paths this source's events mention
	agentCmd  string
}

// NewLocal is this machine's history; claudeDir overrides ~/.claude.
func NewLocal(claudeDir string) *Source {
	home, _ := os.UserHomeDir()
	cfg := paths.FirstNonEmpty(expandUser(claudeDir), os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude"))
	return &Source{Name: "local", Kind: Local, Root: filepath.Join(cfg, "projects"), home: home, homeFixed: true}
}

func NewFolder(name, root, home string) *Source {
	return &Source{Name: name, Kind: Folder, Root: expandUser(root), home: home, homeFixed: home != ""}
}

func NewSSH(name, host string, port int, root, home string) *Source {
	return &Source{Name: name, Kind: SSH, Host: host, Port: port, RemoteRoot: root, home: home, homeFixed: home != "",
		Root: filepath.Join(CacheDir(), "mirror", unsafeName.ReplaceAllString(name, "_"))}
}

var (
	unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
	driveRoot  = regexp.MustCompile(`^/[A-Za-z]:`)
)

// Parse reads NAME=ssh://[user@]host[:port][/path] or NAME=/mounted/folder.
func Parse(spec string) (*Source, error) {
	name, rest := "", spec
	if i := strings.Index(spec, "="); i > 0 && !strings.Contains(spec[:i], "://") {
		name, rest = spec[:i], spec[i+1:]
	}
	if !strings.HasPrefix(rest, "ssh://") {
		return NewFolder(paths.FirstNonEmpty(name, filepath.Base(rest)), rest, ""), nil
	}
	u, err := url.Parse(rest)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("bad ssh source %q", rest)
	}
	host := u.Hostname()
	if u.User != nil {
		host = u.User.Username() + "@" + host
	}
	port := 0
	fmt.Sscan(u.Port(), &port)
	root := u.Path
	if strings.HasPrefix(root, "/~") || driveRoot.MatchString(root) {
		root = root[1:]
	}
	if root == "/" {
		root = ""
	}
	return NewSSH(paths.FirstNonEmpty(name, u.Hostname()), host, port, root, ""), nil
}

// FromConfig makes a source from a config.json entry.
func FromConfig(c models.SourceConfig) *Source {
	if c.SSH != "" {
		return NewSSH(c.Name, c.SSH, c.Port, c.Root, c.Home)
	}
	return NewFolder(c.Name, c.Path, c.Home)
}

func userDir(f func() (string, error)) string {
	d, err := f()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "ai-touch-tracker")
}

func ConfigDir() string { return userDir(os.UserConfigDir) }
func CacheDir() string  { return userDir(os.UserCacheDir) }

func expandUser(p string) string {
	if h, err := os.UserHomeDir(); err == nil {
		return paths.Tilde(p, h)
	}
	return p
}

// ---- state shared with the tracker

// ReadMirror holds the transcripts steady while they're read.
func (s *Source) ReadMirror() func() {
	s.mirror.RLock()
	return s.mirror.RUnlock
}

func (s *Source) Home() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.home
}

// Seen records the paths this source's events mention (SSH syncs stat them)
// and, if no home is known yet, a guess at it.
func (s *Source) Seen(p map[string]bool, home string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = p
	if s.home == "" {
		s.home = home
	}
}

func (s *Source) Info() models.SourceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	where := s.Root
	if s.Kind == SSH {
		where = s.Host
	}
	return models.SourceInfo{Name: s.Name, Kind: s.Kind, Home: s.home, Error: s.err, LastSync: s.lastSync,
		Syncing: s.syncing, Where: where, Live: s.Kind != Folder}
}

// State is what's on disk now at p, on the machine p belongs to.
func (s *Source) State(p string) models.State {
	switch s.Kind {
	case Local:
		return LocalState(p)
	case SSH:
		s.mu.Lock()
		defer s.mu.Unlock()
		if st, ok := s.states[p]; ok {
			return st
		}
	}
	return models.Unknown() // a folder source: the files live on another machine
}

// Current is p's contents now, on the machine p belongs to.
func (s *Source) Current(p string) models.Current {
	switch s.Kind {
	case Local:
		return ReadCurrent(p)
	case SSH:
		var c models.Current
		if err := s.callJSON(models.AgentRequest{Op: "cat", Path: p}, &c, 30*time.Second); err != nil {
			return models.Unavailable(err.Error())
		}
		return c
	}
	return models.Unavailable("Live contents aren't available for a folder source")
}
