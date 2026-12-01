package source

import "testing"

func TestParse(t *testing.T) {
	s, err := Parse("lap=ssh://ryan@lap:2222/~/.claude/projects")
	if err != nil || s.Name != "lap" || s.Host != "ryan@lap" || s.Port != 2222 || s.RemoteRoot != "~/.claude/projects" {
		t.Fatalf("%+v %v", s, err)
	}
	s, _ = Parse("ssh://box")
	if s.Name != "box" || s.RemoteRoot != "" {
		t.Fatalf("%+v", s)
	}
	s, _ = Parse("nas=/mnt/nas/projects")
	if s.Kind != "path" || s.Root != "/mnt/nas/projects" {
		t.Fatalf("%+v", s)
	}
}
