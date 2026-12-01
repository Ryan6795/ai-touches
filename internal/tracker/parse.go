package tracker

// Turning one Claude Code transcript (JSONL) into events.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
	"ai-touch-tracker/internal/shell"
	"ai-touch-tracker/internal/source"
)

// transcript is what one file contributes.
type transcript struct {
	events  []models.Event
	session string
	title   string
	prompt  string
	cwds    []string
}

type toolUse struct {
	id, tool, ts, cwd, model string
	input                    map[string]any
	sidechain                bool
}

type toolResult struct {
	err  bool
	text string
}

// line is the subset of a transcript line we read.
type line struct {
	Type        string `json:"type"`
	SessionID   string `json:"sessionId"`
	AITitle     string `json:"aiTitle"`
	CustomTitle string `json:"customTitle"`
	Summary     string `json:"summary"`
	LastPrompt  string `json:"lastPrompt"`
	Cwd         string `json:"cwd"`
	Timestamp   string `json:"timestamp"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

func parseFile(file string, src *source.Source, cmds []models.CommandRule) (transcript, error) {
	f, err := os.Open(file)
	if err != nil {
		return transcript{}, err
	}
	defer f.Close()
	rel, _ := filepath.Rel(src.Root, file)
	rel = filepath.ToSlash(rel)
	project, _, _ := strings.Cut(rel, "/")
	sidechainFile := strings.Contains(rel, "/subagents/")

	var t transcript
	var uses []toolUse
	results := map[string]toolResult{}
	cwds := map[string]bool{}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		raw, err := r.ReadBytes('\n')
		var d line
		if len(raw) > 0 && json.Unmarshal(raw, &d) == nil {
			if t.session == "" {
				t.session = d.SessionID
			}
			switch {
			case d.Type == "ai-title":
				t.title = d.AITitle
			case (d.Type == "custom-title" || d.Type == "summary") && (d.CustomTitle != "" || d.Summary != ""):
				t.title = paths.FirstNonEmpty(d.CustomTitle, d.Summary)
			case d.Type == "last-prompt":
				t.prompt = d.LastPrompt
			}
			if d.Cwd != "" {
				cwds[d.Cwd] = true
			}
			var blocks []block
			json.Unmarshal(d.Message.Content, &blocks) // a plain string isn't tool use
			for _, b := range blocks {
				switch {
				case d.Type == "assistant" && b.Type == "tool_use":
					uses = append(uses, toolUse{id: b.ID, tool: b.Name, input: b.Input, ts: d.Timestamp,
						cwd: d.Cwd, model: d.Message.Model, sidechain: d.IsSidechain || sidechainFile})
				case d.Type == "user" && b.Type == "tool_result":
					results[b.ToolUseID] = toolResult{b.IsError, head(resultText(b.Content), 2000)}
				}
			}
		}
		if err != nil {
			break
		}
	}
	if t.session == "" {
		t.session = strings.TrimSuffix(filepath.Base(file), ".jsonl")
	}
	for c := range cwds {
		t.cwds = append(t.cwds, c)
	}
	sort.Strings(t.cwds)
	home := paths.FirstNonEmpty(src.Home(), paths.GuessHome(t.cwds))
	for _, u := range uses {
		res, ok := results[u.id]
		t.events = append(t.events, toEvents(u, res, ok, t.session, project, src.Name, home, cmds)...)
	}
	return t, nil
}

func toEvents(u toolUse, res toolResult, haveRes bool, session, project, src, home string, cmds []models.CommandRule) []models.Event {
	in := u.input
	base := models.Event{TS: u.ts, Session: session, Project: project, Src: src, Tool: u.tool, Model: u.model,
		Sidechain: u.sidechain, ToolUseID: u.id, Cwd: u.cwd, Status: "ok"}
	switch {
	case !haveRes:
		base.Status = "pending"
	case res.err:
		base.Status, base.Error = "error", res.text
	}
	file := func(key, action string, d *models.Detail) []models.Event {
		e := base
		e.Path, e.Action, e.Detail = paths.Norm(str(in, key)), action, d
		return []models.Event{e}
	}
	switch u.tool {
	case "Write":
		c := optStr(in, "content")
		if c == nil {
			c = new(string)
		}
		return file("file_path", "write", &models.Detail{Content: c})
	case "Edit":
		return file("file_path", "edit", &models.Detail{Edits: []models.Edit{edit(in)}})
	case "MultiEdit":
		var eds []models.Edit
		list, _ := in["edits"].([]any)
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				eds = append(eds, edit(m))
			}
		}
		return file("file_path", "edit", &models.Detail{Edits: eds})
	case "NotebookEdit":
		return file("notebook_path", "edit", &models.Detail{Edits: []models.Edit{
			{New: optStr(in, "new_source"), Mode: str(in, "edit_mode")}}})
	case "Read":
		return file("file_path", "read", &models.Detail{})
	case "Bash", "PowerShell":
		cmd := str(in, "command")
		var out *string
		if haveRes {
			out = clip(res.text)
		}
		e := base
		e.Action, e.Command, e.Description, e.Detail = "command", cmd, str(in, "description"), &models.Detail{Output: out}
		evs := []models.Event{e}
		if u.tool == "Bash" { // PowerShell is listed, but its file changes aren't inferred
			for _, t := range shell.Targets(cmd, u.cwd, home, cmds) {
				x := base
				x.Path, x.Action, x.Inferred, x.Command, x.Description, x.Detail =
					t.Path, t.Action, true, cmd, e.Description, &models.Detail{}
				evs = append(evs, x)
			}
		}
		return evs
	}
	return nil
}

func edit(m map[string]any) models.Edit {
	all, _ := m["replace_all"].(bool)
	return models.Edit{Old: optStr(m, "old_string"), New: optStr(m, "new_string"), All: all}
}

// ---- helpers for loosely typed tool input

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func optStr(m map[string]any, k string) *string {
	switch v := m[k].(type) {
	case nil:
		return nil
	case string:
		return clip(v)
	default:
		b, _ := json.Marshal(v)
		return clip(string(b))
	}
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct{ Type, Text string }
	json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// head cuts s to at most n bytes without splitting a character.
func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func clip(s string) *string {
	if len(s) > source.MaxText {
		s = head(s, source.MaxText) + fmt.Sprintf("\n… [truncated, %d chars total]", utf8.RuneCountInString(s))
	}
	return &s
}
