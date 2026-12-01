// ai-touches: a local web page showing every file AI agents touched.
//
// Reads Claude Code transcripts from this machine and optionally others
// (over SSH, or a mounted folder) and serves a page on 127.0.0.1.
// Settings, sources and rules come from config.json; flags override it.
// `ai-touches agent` is the remote helper SSH sources run. See README.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"ai-touch-tracker/internal/config"
	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
	"ai-touch-tracker/internal/rules"
	"ai-touch-tracker/internal/server"
	"ai-touch-tracker/internal/source"
	"ai-touch-tracker/internal/tracker"
)

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ", ") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func main() {
	if len(os.Args) > 1 && os.Args[1] == "agent" {
		check(source.RunAgent())
		return
	}
	var extra listFlag
	file := flag.String("config", filepath.Join(source.ConfigDir(), "config.json"), "config file")
	port := flag.Int("port", 8765, "port to serve on (env AI_TOUCHES_PORT)")
	listen := flag.String("listen", "127.0.0.1", "address to bind, e.g. 0.0.0.0 for every interface (env AI_TOUCHES_LISTEN)")
	var hosts listFlag
	flag.Var(&hosts, "allow-host", "extra host name the page answers to, or * for any (repeatable; env AI_TOUCHES_ALLOWED_HOSTS, comma-separated)")
	noBrowser := flag.Bool("no-browser", false, "don't open a browser")
	noLocal := flag.Bool("no-local", false, "don't read this machine's history")
	every := flag.Duration("sync-interval", 15*time.Second, "time between SSH syncs")
	checkOnly := flag.Bool("check", false, "check the config file and exit")
	flag.Var(&extra, "source", "extra history: NAME=ssh://[user@]host[:port][/path] or NAME=/mounted/folder (repeatable)")
	flag.Parse()

	cfg, err := config.Load(*file)
	check(err)
	if *checkOnly {
		fmt.Printf("%s: ok (%d sources, %d rules, %d commands)\n", *file, len(cfg.Sources), len(cfg.Rules), len(cfg.Commands))
		return
	}
	set := map[string]bool{} // flags given on the command line win over the config
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["port"] {
		if p, err := strconv.Atoi(os.Getenv("AI_TOUCHES_PORT")); err == nil {
			*port = p
		} else if cfg.Port != 0 {
			*port = cfg.Port
		}
	}
	if !set["listen"] {
		*listen = paths.FirstNonEmpty(os.Getenv("AI_TOUCHES_LISTEN"), cfg.Listen, *listen)
	}
	if !set["allow-host"] {
		if env := os.Getenv("AI_TOUCHES_ALLOWED_HOSTS"); env != "" {
			hosts = strings.Split(env, ",")
		} else {
			hosts = cfg.AllowedHosts
		}
	}
	if !set["no-browser"] && cfg.OpenBrowser != nil {
		*noBrowser = !*cfg.OpenBrowser
	}
	if !set["no-local"] && cfg.Local != nil {
		*noLocal = !*cfg.Local
	}
	if !set["sync-interval"] && cfg.SyncInterval != "" {
		*every, _ = time.ParseDuration(cfg.SyncInterval) // checked by config.Load
	}

	urlHost := *listen // where this machine reaches the server
	if ip := net.ParseIP(urlHost); urlHost == "" || ip != nil && ip.IsUnspecified() {
		urlHost = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(urlHost, strconv.Itoa(*port)) + "/"
	if running(url) {
		fmt.Println("AI Touch Tracker is already running at", url)
		if !*noBrowser {
			openBrowser(url)
		}
		return
	}

	sources, err := loadSources(cfg, !*noLocal, extra)
	check(err)
	rs, _ := rules.Compile(cfg.Rules) // checked by config.Load
	refresh := cfg.Refresh
	if refresh <= 0 {
		refresh = 5
	}
	tr := tracker.New(sources, rs, cfg.Commands, refresh)
	ln, err := net.Listen("tcp", net.JoinHostPort(*listen, strconv.Itoa(*port)))
	check(err)

	fmt.Println("AI Touch Tracker ->", url)
	if *listen != "127.0.0.1" {
		fmt.Printf("  listening on %s; allowed hosts: localhost %s\n", ln.Addr(), strings.Join(hosts, " "))
	}
	for _, s := range sources {
		fmt.Printf("  %s: %s\n", s.Name, s.Info().Where)
		if s.Kind == source.SSH {
			go s.SyncLoop(*every, func() { tr.Load() })
		}
	}
	if n := len(cfg.Rules) + len(cfg.Commands); n > 0 {
		fmt.Printf("  %d rules, %d custom commands from %s\n", len(cfg.Rules), len(cfg.Commands), *file)
	}
	if !*noBrowser {
		go func() { time.Sleep(300 * time.Millisecond); openBrowser(url) }()
	}
	check(http.Serve(ln, server.New(tr, hosts)))
}

func loadSources(cfg models.Config, local bool, extra []string) ([]*source.Source, error) {
	var out []*source.Source
	if local {
		out = append(out, source.NewLocal(cfg.ClaudeDir))
	}
	for _, c := range cfg.Sources {
		out = append(out, source.FromConfig(c))
	}
	for _, spec := range extra {
		s, err := source.Parse(spec)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	seen := map[string]bool{}
	for _, s := range out {
		if seen[s.Name] {
			return nil, fmt.Errorf("duplicate source name %q", s.Name)
		}
		seen[s.Name] = true
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no sources: turn on local or add a source")
	}
	return out, nil
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "ai-touches:", err)
		os.Exit(1)
	}
}

// running reports whether an instance is already serving url.
func running(url string) bool {
	c := http.Client{Timeout: time.Second}
	r, err := c.Get(url + "api/ping")
	if err != nil {
		return false
	}
	defer r.Body.Close()
	var v map[string]string
	return json.NewDecoder(r.Body).Decode(&v) == nil && v["app"] == server.AppID
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}
