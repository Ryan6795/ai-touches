// Package models holds the data types shared across the app: what the page
// receives as JSON, and the messages exchanged with the remote helper.
package models

// Edit is one old -> new replacement made by an Edit/MultiEdit/NotebookEdit.
type Edit struct {
	Old  *string `json:"old"`
	New  *string `json:"new"`
	All  bool    `json:"all"`
	Mode string  `json:"mode,omitempty"`
}

// Detail is the heavy part of an event, served only on request.
type Detail struct {
	Content *string `json:"content,omitempty"` // Write
	Edits   []Edit  `json:"edits,omitempty"`   // Edit, MultiEdit, NotebookEdit
	Output  *string `json:"output,omitempty"`  // Bash, PowerShell
}

// Event is one thing an AI did: a tool call, or a file a command touched.
type Event struct {
	ID          int      `json:"id"`
	TS          string   `json:"ts"`
	Session     string   `json:"session"`
	Project     string   `json:"project"`
	Src         string   `json:"src"`
	Tool        string   `json:"tool"`
	Model       string   `json:"model"`
	Sidechain   bool     `json:"sidechain"`
	ToolUseID   string   `json:"toolUseId"`
	Cwd         string   `json:"cwd"`
	Status      string   `json:"status"` // ok | error | pending
	Error       string   `json:"error,omitempty"`
	Path        string   `json:"path"` // empty for commands
	Action      string   `json:"action"`
	Inferred    bool     `json:"inferred"` // guessed from a shell command
	Command     string   `json:"command,omitempty"`
	Description string   `json:"description,omitempty"`
	Detail      *Detail  `json:"detail,omitempty"`
	Lines       *int     `json:"lines,omitempty"`   // writes, in summaries
	Added       *int     `json:"added,omitempty"`   // edits, in summaries
	Removed     *int     `json:"removed,omitempty"` // edits, in summaries
	Tags        []string `json:"tags,omitempty"`    // from tag rules
	Flags       []Flag   `json:"flags,omitempty"`   // from flag rules
}

// Flag marks an event a rule considers worth attention.
type Flag struct {
	Name     string `json:"name"`
	Severity string `json:"severity"` // low | medium | high
}

// Session is one Claude Code conversation.
type Session struct {
	ID         string   `json:"id"`
	Src        string   `json:"src"`
	Title      string   `json:"title"`
	LastPrompt string   `json:"lastPrompt"`
	Cwds       []string `json:"cwds"`
	Project    string   `json:"project"`
	Start      string   `json:"start"`
	End        string   `json:"end"`
	Count      int      `json:"count"`
}

// State is what's on disk now at a path. Exists is absent when unknown.
type State struct {
	Exists  *bool   `json:"exists,omitempty"`
	Mtime   float64 `json:"mtime,omitempty"`
	Size    int64   `json:"size"`
	IsDir   bool    `json:"isDir,omitempty"`
	Unknown bool    `json:"unknown,omitempty"`
}

func Present(mtime float64, size int64, dir bool) State {
	t := true
	return State{Exists: &t, Mtime: mtime, Size: size, IsDir: dir}
}

func Missing() State {
	f := false
	return State{Exists: &f}
}

func Unknown() State { return State{Unknown: true} }

// FileInfo aggregates every event for one path on one source.
type FileInfo struct {
	Src          string         `json:"src"`
	Path         string         `json:"path"`
	Actions      map[string]int `json:"actions"`
	Sessions     []string       `json:"sessions"`
	First        string         `json:"first"`
	Last         string         `json:"last"`
	LastWrite    *string        `json:"lastWrite"`
	Count        int            `json:"count"`
	InferredOnly bool           `json:"inferredOnly"`
	Errors       int            `json:"errors"`
	State        State          `json:"state"`
}

// SourceInfo is a source's status as shown in the page.
type SourceInfo struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"` // local | path | ssh
	Home     string  `json:"home"`
	Error    string  `json:"error,omitempty"`
	LastSync float64 `json:"lastSync,omitempty"`
	Syncing  bool    `json:"syncing"`
	Where    string  `json:"where"`
	Live     bool    `json:"live"`
}

// Summary is everything the page needs, minus event details.
type Summary struct {
	Refresh  int          `json:"refresh"` // seconds between page refreshes
	Sources  []SourceInfo `json:"sources"`
	Events   []Event      `json:"events"`
	Files    []*FileInfo  `json:"files"`
	Sessions []*Session   `json:"sessions"`
}

// Target is a file a shell command modified.
type Target struct{ Path, Action string }

// Current is a file's contents now, for "View current".
type Current struct {
	Text      *string  `json:"text,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
	Dir       []string `json:"dir,omitempty"`
	Binary    bool     `json:"binary,omitempty"`
	Size      int64    `json:"size,omitempty"`
	Missing   bool     `json:"missing,omitempty"`
	Error     string   `json:"error,omitempty"`
}

func Unavailable(msg string) Current { return Current{Missing: true, Error: msg} }

// ---- remote helper protocol: one AgentRequest line in; for "sync" a
// SyncHeader line then a Chunk line + Chunk.Len raw bytes per transcript,
// for "cat" one Current line.

type AgentRequest struct {
	Op   string           `json:"op"` // sync | cat
	Root string           `json:"root,omitempty"`
	Have map[string]int64 `json:"have,omitempty"` // mirror sizes by relative path
	Stat []string         `json:"stat,omitempty"`
	Path string           `json:"path,omitempty"`
}

type SyncHeader struct {
	Home   string           `json:"home"`
	Root   string           `json:"root"`
	Exists bool             `json:"exists"`
	Files  []string         `json:"files"`
	States map[string]State `json:"states"`
	Count  int              `json:"count"`
}

type Chunk struct {
	Rel string `json:"rel"`
	Off int64  `json:"off"`
	Len int64  `json:"len"`
}

// ---- configuration (config.json)

type Config struct {
	Port         int            `json:"port,omitempty"`
	Listen       string         `json:"listen,omitempty"`       // address to bind, default 127.0.0.1
	AllowedHosts []string       `json:"allowedHosts,omitempty"` // extra Host names the page answers to; "*" for any
	OpenBrowser  *bool          `json:"openBrowser,omitempty"`
	SyncInterval string         `json:"syncInterval,omitempty"`   // e.g. "15s"
	Refresh      int            `json:"refreshSeconds,omitempty"` // page refresh
	Local        *bool          `json:"local,omitempty"`          // read this machine's history
	ClaudeDir    string         `json:"claudeDir,omitempty"`      // default ~/.claude
	Sources      []SourceConfig `json:"sources,omitempty"`
	Rules        []Rule         `json:"rules,omitempty"`
	Commands     []CommandRule  `json:"commands,omitempty"`
}

// SourceConfig is another machine: "ssh" for SSH, "path" for a mounted folder.
type SourceConfig struct {
	Name string `json:"name"`
	SSH  string `json:"ssh,omitempty"`
	Port int    `json:"port,omitempty"`
	Root string `json:"root,omitempty"` // remote transcripts dir, default ~/.claude/projects
	Path string `json:"path,omitempty"`
	Home string `json:"home,omitempty"`
}

// Rule matches events (every matcher given must match) and applies its effects.
type Rule struct {
	Name string `json:"name,omitempty"`

	Paths   []string `json:"paths,omitempty"`   // globs: *, ?, **, ~; no slash = file name; a dir matches what's inside
	Actions []string `json:"actions,omitempty"` // write, edit, read, delete, command, ... or "modify" for any change
	Tools   []string `json:"tools,omitempty"`   // Write, Edit, Bash, ...
	Sources []string `json:"sources,omitempty"` // source names
	Command string   `json:"command,omitempty"` // regex on the shell command

	Hide     bool   `json:"hide,omitempty"`
	Tag      string `json:"tag,omitempty"`
	Flag     string `json:"flag,omitempty"`
	Severity string `json:"severity,omitempty"` // low | medium (default) | high
}

// CommandRule teaches the shell parser a command: "mytool clean" + action
// "delete" means `mytool clean a b` deletes a and b.
type CommandRule struct {
	Command string `json:"command"`        // program, then any subcommand words
	Action  string `json:"action"`         // delete, write, edit, create, ...
	Args    string `json:"args,omitempty"` // all (default) | first | last | cwd
}
