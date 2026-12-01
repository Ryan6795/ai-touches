// Package rules applies config rules to events: hide them, tag them, or
// flag them for attention.
package rules

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
)

// Modify is the action alias for "any change": everything but read and command.
const Modify = "modify"

var severities = map[string]int{"low": 1, "medium": 2, "high": 3}

type Set struct{ rules []*rule }

type rule struct {
	models.Rule
	label    string
	command  *regexp.Regexp
	actions  map[string]bool
	tools    map[string]bool
	sources  map[string]bool
	mu       sync.Mutex
	byHome   map[string][]*regexp.Regexp // path globs compiled with ~ expanded, per home
	sevLevel int
}

// Compile checks and prepares rules.
func Compile(rs []models.Rule) (*Set, error) {
	s := &Set{}
	for i, r := range rs {
		c := &rule{Rule: r, label: fmt.Sprintf("rules[%d]", i), byHome: map[string][]*regexp.Regexp{},
			actions: lookup(r.Actions), tools: lookup(r.Tools), sources: lookup(r.Sources)}
		if r.Name != "" {
			c.label += " (" + r.Name + ")"
		}
		if !r.Hide && r.Tag == "" && r.Flag == "" {
			return nil, fmt.Errorf("%s: does nothing: set hide, tag or flag", c.label)
		}
		if len(r.Paths)+len(r.Actions)+len(r.Tools)+len(r.Sources) == 0 && r.Command == "" {
			return nil, fmt.Errorf("%s: matches everything: give paths, actions, tools, sources or command", c.label)
		}
		if r.Command != "" {
			re, err := regexp.Compile(r.Command)
			if err != nil {
				return nil, fmt.Errorf("%s: command: %v", c.label, err)
			}
			c.command = re
		}
		if r.Flag != "" {
			c.Severity = paths.FirstNonEmpty(r.Severity, "medium")
			if c.sevLevel = severities[c.Severity]; c.sevLevel == 0 {
				return nil, fmt.Errorf("%s: severity must be low, medium or high", c.label)
			}
		}
		if _, err := c.globs(""); err != nil {
			return nil, fmt.Errorf("%s: %v", c.label, err)
		}
		s.rules = append(s.rules, c)
	}
	return s, nil
}

func lookup(xs []string) map[string]bool {
	if len(xs) == 0 {
		return nil
	}
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// Apply drops hidden events and adds tags and flags to the rest. home gives
// each source's home directory, for ~ in path patterns.
func (s *Set) Apply(events []models.Event, home func(src string) string) []models.Event {
	if s == nil || len(s.rules) == 0 {
		return events
	}
	out := events[:0]
next:
	for _, e := range events {
		e.Tags, e.Flags = nil, nil
		for _, r := range s.rules {
			if !r.match(e, home(e.Src)) {
				continue
			}
			if r.Hide {
				continue next
			}
			if r.Tag != "" && !contains(e.Tags, r.Tag) {
				e.Tags = append(e.Tags, r.Tag)
			}
			if r.Flag != "" {
				e.Flags = append(e.Flags, models.Flag{Name: r.Flag, Severity: r.Severity})
			}
		}
		out = append(out, e)
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func (r *rule) match(e models.Event, home string) bool {
	if r.sources != nil && !r.sources[e.Src] {
		return false
	}
	if r.tools != nil && !r.tools[e.Tool] {
		return false
	}
	if r.actions != nil && !r.actions[e.Action] &&
		!(r.actions[Modify] && e.Action != "read" && e.Action != "command") {
		return false
	}
	if r.command != nil && (e.Command == "" || !r.command.MatchString(e.Command)) {
		return false
	}
	if len(r.Paths) > 0 {
		if e.Path == "" {
			return false
		}
		globs, _ := r.globs(home)
		p := strings.ReplaceAll(e.Path, `\`, "/")
		if paths.IsWin(e.Path) {
			p = strings.ToLower(p) // Windows paths ignore case
		}
		for _, g := range globs {
			if g.MatchString(p) {
				return true
			}
		}
		return false
	}
	return true
}

// globs compiles the path patterns for one home directory (cached).
func (r *rule) globs(home string) ([]*regexp.Regexp, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g, ok := r.byHome[home]; ok {
		return g, nil
	}
	var out []*regexp.Regexp
	for _, p := range r.Paths {
		pat := strings.ReplaceAll(paths.Tilde(p, home), `\`, "/")
		if paths.IsWin(paths.Tilde(p, home)) {
			pat = strings.ToLower(pat)
		}
		re, err := regexp.Compile(Glob(pat))
		if err != nil {
			return nil, fmt.Errorf("paths %q: %v", p, err)
		}
		out = append(out, re)
	}
	r.byHome[home] = out
	return out, nil
}

// Glob turns a path pattern into a regexp. "*" and "?" stay within one path
// segment, "**" spans any number; a pattern with no slash matches a file
// name anywhere; a match on a directory covers everything inside it.
func Glob(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '*' && i+1 < len(p) && p[i+1] == '*':
			i++
			if i+1 < len(p) && p[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	if !strings.Contains(strings.TrimSuffix(p, "/"), "/") {
		return "(?:^|/)" + b.String() + "(?:/.*)?$"
	}
	return "^" + b.String() + "(?:/.*)?$"
}
