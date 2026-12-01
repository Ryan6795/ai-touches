package rules

import (
	"regexp"
	"testing"

	"ai-touch-tracker/internal/models"
)

func TestGlob(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"/home/r/.ssh", "/home/r/.ssh/id_ed25519", true},
		{"/home/r/.ssh/**", "/home/r/.ssh/keys/a", true},
		{"/home/r/.ssh", "/home/r/.sshx", false},
		{".env*", "/w/app/.env.local", true},
		{".env*", "/w/app/.environment/x", true}, // a directory named like it
		{"*.lock", "/w/app/package.lock", true},
		{"**/node_modules/**", "/w/app/node_modules/x/y.js", true},
		{"**/node_modules", "/node_modules", true},
		{"/w/*.go", "/w/a.go", true},
		{"/w/*.go", "/w/sub/a.go", false},
		{"/w/?.go", "/w/ab.go", false},
	}
	for _, c := range cases {
		if got := regexp.MustCompile(Glob(c.pat)).MatchString(c.path); got != c.want {
			t.Errorf("%q vs %q: got %v", c.pat, c.path, got)
		}
	}
}

func TestApply(t *testing.T) {
	s, err := Compile([]models.Rule{
		{Paths: []string{"**/node_modules/**"}, Hide: true},
		{Name: "secrets", Paths: []string{"~/.ssh", ".env*"}, Actions: []string{Modify}, Flag: "secret", Severity: "high"},
		{Paths: []string{"~/git/work"}, Tag: "work"},
		{Command: `rm\s+-rf`, Flag: "rm -rf"},
		{Sources: []string{"laptop"}, Tag: "laptop"},
	})
	if err != nil {
		t.Fatal(err)
	}
	home := func(src string) string {
		if src == "win" {
			return `C:\Users\R`
		}
		return "/home/r"
	}
	ev := []models.Event{
		{Src: "local", Path: "/home/r/git/work/node_modules/a.js", Action: "write"},
		{Src: "local", Path: "/home/r/.ssh/config", Action: "edit"},
		{Src: "local", Path: "/home/r/.ssh/config", Action: "read"},
		{Src: "win", Path: `C:\users\r\.SSH\known_hosts`, Action: "delete"},
		{Src: "local", Path: "/home/r/git/work/.env", Action: "write"},
		{Src: "laptop", Action: "command", Command: "rm -rf build"},
	}
	got := s.Apply(ev, home)
	if len(got) != 5 {
		t.Fatalf("node_modules not hidden: %d events", len(got))
	}
	want := []struct {
		flags int
		tags  []string
	}{{1, nil}, {0, nil}, {1, nil}, {1, []string{"work"}}, {1, []string{"laptop"}}}
	for i, w := range want {
		if len(got[i].Flags) != w.flags || len(got[i].Tags) != len(w.tags) || (len(w.tags) > 0 && got[i].Tags[0] != w.tags[0]) {
			t.Errorf("event %d (%s %s): flags %v tags %v", i, got[i].Action, got[i].Path, got[i].Flags, got[i].Tags)
		}
	}
	if got[0].Flags[0].Severity != "high" || got[4].Flags[0].Severity != "medium" {
		t.Errorf("severities: %v %v", got[0].Flags, got[4].Flags)
	}
}

func TestCompileErrors(t *testing.T) {
	for _, r := range []models.Rule{
		{Paths: []string{"/x"}},   // no effect
		{Hide: true},              // matches everything
		{Command: "(", Flag: "x"}, // bad regex
		{Paths: []string{"/x"}, Flag: "x", Severity: "urgent"}, // bad severity
	} {
		if _, err := Compile([]models.Rule{r}); err == nil {
			t.Errorf("%+v: expected an error", r)
		}
	}
}
