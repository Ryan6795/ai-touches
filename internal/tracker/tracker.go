// Package tracker reads every source's transcripts (re-parsing only files
// that changed) and builds what the page shows.
package tracker

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
	"ai-touch-tracker/internal/rules"
	"ai-touch-tracker/internal/source"
)

type Tracker struct {
	Sources  []*source.Source
	Rules    *rules.Set
	Commands []models.CommandRule // extra shell commands
	Refresh  int                  // seconds between page refreshes

	mu    sync.Mutex
	cache map[string]cached // transcript path -> parsed, while unchanged
}

type cached struct {
	mtime, size int64
	t           transcript
}

func New(sources []*source.Source, rs *rules.Set, cmds []models.CommandRule, refresh int) *Tracker {
	return &Tracker{Sources: sources, Rules: rs, Commands: cmds, Refresh: refresh, cache: map[string]cached{}}
}

func (tr *Tracker) Source(name string) *source.Source {
	for _, s := range tr.Sources {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// Load returns every event (oldest first, IDs in that order) and session.
func (tr *Tracker) Load() ([]models.Event, map[string]*models.Session) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var events []models.Event
	sessions := map[string]*models.Session{}
	cwds := map[string]map[string]bool{} // session -> cwds
	seen := map[string]bool{}
	for _, src := range tr.Sources {
		unlock := src.ReadMirror()
		for _, f := range source.Transcripts(src.Root) {
			st, err := os.Stat(f)
			if err != nil {
				continue
			}
			seen[f] = true
			c, ok := tr.cache[f]
			if !ok || c.mtime != st.ModTime().UnixNano() || c.size != st.Size() {
				t, err := parseFile(f, src, tr.Commands)
				if err != nil {
					continue
				}
				c = cached{st.ModTime().UnixNano(), st.Size(), t}
				tr.cache[f] = c
			}
			events = append(events, c.t.events...)
			s := sessions[c.t.session]
			if s == nil {
				rel, _ := filepath.Rel(src.Root, f)
				project, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
				s = &models.Session{ID: c.t.session, Src: src.Name, Project: project}
				sessions[s.ID] = s
				cwds[s.ID] = map[string]bool{}
			}
			s.Title = paths.FirstNonEmpty(s.Title, c.t.title)
			s.LastPrompt = paths.FirstNonEmpty(s.LastPrompt, c.t.prompt)
			for _, cw := range c.t.cwds {
				cwds[s.ID][cw] = true
			}
		}
		unlock()
	}
	for f := range tr.cache {
		if !seen[f] {
			delete(tr.cache, f)
		}
	}

	events = tr.Rules.Apply(events, func(name string) string { return tr.Source(name).Home() })
	sort.SliceStable(events, func(i, j int) bool { return events[i].TS < events[j].TS })
	bySession := map[string][]int{}
	for i := range events {
		events[i].ID = i
		bySession[events[i].Session] = append(bySession[events[i].Session], i)
	}
	for _, s := range sessions {
		s.Cwds = sortedKeys(cwds[s.ID])
		if idx := bySession[s.ID]; len(idx) > 0 {
			s.Start, s.End, s.Count = events[idx[0]].TS, events[idx[len(idx)-1]].TS, len(idx)
		}
	}
	for _, src := range tr.Sources {
		touched := map[string]bool{}
		for _, e := range events {
			if e.Src == src.Name && e.Path != "" {
				touched[e.Path] = true
			}
		}
		var all []string
		for _, s := range sessions {
			if s.Src == src.Name {
				all = append(all, s.Cwds...)
			}
		}
		sort.Strings(all)
		src.Seen(touched, paths.GuessHome(all))
	}
	return events, sessions
}

// Touched reports whether the AI touched path on the named source.
func (tr *Tracker) Touched(src, path string) bool {
	if path == "" {
		return false
	}
	events, _ := tr.Load()
	for _, e := range events {
		if e.Src == src && e.Path == path {
			return true
		}
	}
	return false
}

// Summary is everything the page needs, with event details left out.
func (tr *Tracker) Summary() models.Summary {
	events, sessions := tr.Load()
	files := map[[2]string]*models.FileInfo{}
	fileSessions := map[[2]string]map[string]bool{}
	var order [][2]string
	for _, e := range events {
		if e.Path == "" {
			continue
		}
		k := [2]string{e.Src, e.Path}
		f := files[k]
		if f == nil {
			f = &models.FileInfo{Src: e.Src, Path: e.Path, Actions: map[string]int{}, First: e.TS, InferredOnly: true}
			files[k], fileSessions[k] = f, map[string]bool{}
			order = append(order, k)
		}
		f.Actions[e.Action]++
		fileSessions[k][e.Session] = true
		f.Last = e.TS
		f.Count++
		if e.Status == "error" {
			f.Errors++
		}
		if !e.Inferred {
			f.InferredOnly = false
		}
		if e.Action != "read" && e.Status != "error" {
			ts := e.TS
			f.LastWrite = &ts
		}
	}
	out := models.Summary{Refresh: tr.Refresh, Files: make([]*models.FileInfo, 0, len(order)), Events: make([]models.Event, len(events))}
	for _, k := range order {
		f := files[k]
		f.Sessions = sortedKeys(fileSessions[k])
		f.State = tr.Source(f.Src).State(f.Path)
		out.Files = append(out.Files, f)
	}
	for i, e := range events {
		out.Events[i] = light(e)
	}
	for _, s := range sessions {
		out.Sessions = append(out.Sessions, s)
	}
	sort.Slice(out.Sessions, func(i, j int) bool { return out.Sessions[i].ID < out.Sessions[j].ID })
	for _, s := range tr.Sources {
		out.Sources = append(out.Sources, s.Info())
	}
	return out
}

// light drops an event's detail, keeping line counts for the list views.
func light(e models.Event) models.Event {
	lines := func(s *string) int {
		if s == nil {
			return 1
		}
		return strings.Count(*s, "\n") + 1
	}
	switch e.Action {
	case "write":
		n := lines(e.Detail.Content)
		e.Lines = &n
	case "edit":
		a, r := 0, 0
		for _, ed := range e.Detail.Edits {
			a += lines(ed.New)
			if ed.Old != nil {
				r += lines(ed.Old)
			}
		}
		e.Added, e.Removed = &a, &r
	}
	e.Detail = nil
	return e
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
