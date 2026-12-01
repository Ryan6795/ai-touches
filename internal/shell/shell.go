// Package shell works out, best-effort, which files a Bash command modified.
// It uses a real shell parser and evaluates only what's knowable statically
// (literals, quotes, ~ and variables assigned earlier in the same command).
package shell

import (
	"regexp"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	wrappers = set("sudo", "doas", "env", "nohup", "time", "command", "exec", "nice", "xargs")
	simple   = map[string]string{ // command -> action applied to every non-flag argument
		"rm": "delete", "rmdir": "delete", "unlink": "delete", "shred": "delete",
		"touch": "create", "mkdir": "create", "truncate": "write",
		"trash": "delete", "trash-put": "delete",
	}
	skipTargets = set("/dev/null", "/dev/stdout", "/dev/stderr", "/dev/tty", "-", "nul", "NUL")
	assignRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	perlInPlace = regexp.MustCompile(`^-\w*i\w*$`)
)

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func unescape(s string, dq bool) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (!dq || strings.IndexByte("$`\"\\\n", s[i+1]) >= 0) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Targets lists the files cmd, run in cwd, would modify. custom teaches it
// extra commands; they win over the built-in ones.
func Targets(cmd, cwd, home string, custom []models.CommandRule) []models.Target {
	win := paths.IsWin(cwd) || (cwd == "" && paths.IsWin(home))
	env := map[string]string{"HOME": paths.FirstNonEmpty(home, "~"), "PWD": paths.FirstNonEmpty(cwd, home, "/")}
	if win {
		env["USERPROFILE"] = env["HOME"]
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return nil
	}

	var out []models.Target
	seen := map[models.Target]bool{}
	add := func(p, act string) {
		if p == "" || skipTargets[p] || strings.HasPrefix(p, "/proc/") || strings.HasPrefix(p, "/dev/") {
			return
		}
		t := models.Target{Path: paths.Resolve(p, env["PWD"], home, win), Action: act}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	param := func(x *syntax.ParamExp) (string, bool) {
		if x.Exp != nil || x.Slice != nil || x.Repl != nil || x.Length || x.Width || x.Excl || x.Index != nil || x.Names != 0 || x.Param == nil {
			return "", false
		}
		v, ok := env[x.Param.Value]
		return v, ok
	}
	word := func(w *syntax.Word) (string, bool) {
		if w == nil {
			return "", false
		}
		var b strings.Builder
		for i, part := range w.Parts {
			switch x := part.(type) {
			case *syntax.Lit:
				v := unescape(x.Value, false)
				if i == 0 {
					v = paths.Tilde(v, home)
				}
				b.WriteString(v)
			case *syntax.SglQuoted:
				b.WriteString(x.Value)
			case *syntax.DblQuoted:
				for _, q := range x.Parts {
					switch y := q.(type) {
					case *syntax.Lit:
						b.WriteString(unescape(y.Value, true))
					case *syntax.ParamExp:
						v, ok := param(y)
						if !ok {
							return "", false
						}
						b.WriteString(v)
					default:
						return "", false
					}
				}
			case *syntax.ParamExp:
				v, ok := param(x)
				if !ok {
					return "", false
				}
				b.WriteString(v)
			case *syntax.ExtGlob: // +(a|b), or zsh qualifiers like *(N): keep as a wildcard
				if !strings.HasSuffix(b.String(), "*") {
					b.WriteString("*")
				}
			default: // command substitution, arithmetic...
				return "", false
			}
		}
		return b.String(), true
	}
	assign := func(a *syntax.Assign) {
		if a.Name == nil || a.Value == nil {
			return
		}
		if v, ok := word(a.Value); ok {
			env[a.Name.Value] = v
		}
	}

	call := func(args []string) {
		for len(args) > 0 && (assignRe.MatchString(args[0]) || wrappers[args[0]]) {
			args = args[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
		}
		if len(args) == 0 {
			return
		}
		prog := args[0]
		if i := strings.LastIndexAny(prog, `/\`); i >= 0 {
			prog = prog[i+1:]
		}
		prog = strings.TrimSuffix(strings.ToLower(prog), ".exe")
		args = args[1:]
		var positional []string
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				positional = append(positional, a)
			}
		}
		has := func(f string) bool {
			for _, a := range args {
				if a == f {
					return true
				}
			}
			return false
		}
		if prog != "cd" && applyCustom(custom, prog, positional, env["PWD"], add) {
			return
		}
		switch {
		case prog == "cd":
			if len(args) > 0 && args[0] != "" {
				env["PWD"] = paths.Resolve(args[0], env["PWD"], home, win)
			}
		case simple[prog] != "":
			for _, a := range positional {
				add(a, simple[prog])
			}
		case prog == "tee":
			act := "write"
			if has("-a") {
				act = "append"
			}
			for _, a := range positional {
				add(a, act)
			}
		case prog == "chmod" || prog == "chown" || prog == "chgrp":
			for i, a := range positional {
				if i > 0 {
					add(a, "chmod")
				}
			}
		case prog == "mv" || prog == "cp" || prog == "install" || prog == "rsync" || prog == "ln":
			var dest string
			var srcs []string
			if j := indexOf(args, "-t"); j >= 0 {
				if j+1 < len(args) {
					dest = args[j+1]
				}
				for _, a := range positional {
					if a != dest {
						srcs = append(srcs, a)
					}
				}
			} else if len(positional) >= 2 {
				dest, srcs = positional[len(positional)-1], positional[:len(positional)-1]
			} else {
				return
			}
			verb := map[string]string{"mv": "move", "ln": "link"}[prog]
			if verb == "" {
				verb = "copy"
			}
			add(dest, verb)
			if prog == "mv" {
				for _, s := range srcs {
					add(s, "delete")
				}
			}
		case prog == "sed" || prog == "perl":
			inPlace := false
			for _, a := range args {
				if strings.HasPrefix(a, "-i") || strings.HasPrefix(a, "--in-place") || (prog == "perl" && perlInPlace.MatchString(a)) {
					inPlace = true
				}
			}
			if !inPlace {
				return
			}
			var files []string
			scriptGiven, skip := false, false
			for _, a := range args {
				switch {
				case skip:
					skip = false
				case a == "-e" || a == "--expression" || a == "-f" || a == "--file":
					skip, scriptGiven = true, true
				case !strings.HasPrefix(a, "-"):
					files = append(files, a)
				}
			}
			if !scriptGiven && len(files) > 0 {
				files = files[1:]
			}
			for _, f := range files {
				add(f, "edit")
			}
		case prog == "git" && len(positional) > 0:
			switch positional[0] {
			case "checkout", "restore", "reset", "clean", "stash":
				add(env["PWD"], "git "+positional[0])
			}
		}
	}

	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.Stmt:
			for _, r := range x.Redirs {
				act := ""
				switch r.Op {
				case syntax.RdrOut, syntax.ClbOut, syntax.RdrAll:
					act = "write"
				case syntax.AppOut, syntax.AppAll:
					act = "append"
				}
				if act != "" {
					if s, ok := word(r.Word); ok {
						add(s, act)
					}
				}
			}
		case *syntax.DeclClause:
			for _, a := range x.Args {
				assign(a)
			}
		case *syntax.CallExpr:
			if len(x.Args) == 0 {
				for _, a := range x.Assigns {
					assign(a)
				}
				return true
			}
			args := make([]string, len(x.Args))
			for i, w := range x.Args {
				args[i], _ = word(w) // unknown words become "" and are skipped by add
			}
			call(args)
		}
		return true
	})
	return out
}

func indexOf(xs []string, s string) int {
	for i, x := range xs {
		if x == s {
			return i
		}
	}
	return -1
}

// applyCustom runs the first command rule matching prog and its leading
// positional words, reporting whether one matched.
func applyCustom(custom []models.CommandRule, prog string, positional []string, pwd string, add func(p, act string)) bool {
	for _, c := range custom {
		words := strings.Fields(c.Command)
		if len(words) == 0 || strings.ToLower(words[0]) != prog || len(positional) < len(words)-1 {
			continue
		}
		rest, ok := positional, true
		for _, w := range words[1:] {
			if rest[0] != w {
				ok = false
				break
			}
			rest = rest[1:]
		}
		if !ok {
			continue
		}
		switch c.Args {
		case "first":
			rest = rest[:min(1, len(rest))]
		case "last":
			rest = rest[max(0, len(rest)-1):]
		case "cwd":
			rest = []string{pwd}
		}
		for _, a := range rest {
			add(a, c.Action)
		}
		return true
	}
	return false
}
