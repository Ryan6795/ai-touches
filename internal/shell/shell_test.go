package shell

import (
	"reflect"
	"testing"

	"ai-touch-tracker/internal/models"
)

func tg(p, a string) models.Target { return models.Target{Path: p, Action: a} }

func TestTargets(t *testing.T) {
	const wh, wc = `C:\Users\ryan`, `C:\Users\ryan\proj`
	cases := []struct {
		cmd, cwd, home string
		want           []models.Target
	}{
		{"echo hi > out.txt", wc, wh, []models.Target{tg(`C:\Users\ryan\proj\out.txt`, "write")}},
		{"rm /c/Users/ryan/a.txt", wc, wh, []models.Target{tg(`C:\Users\ryan\a.txt`, "delete")}},
		{"cp x.txt ~/y.txt", wc, wh, []models.Target{tg(`C:\Users\ryan\y.txt`, "copy")}},
		{"sed -i s/a/b/ C:/Users/ryan/z.py", wc, wh, []models.Target{tg(`C:\Users\ryan\z.py`, "edit")}},
		{"echo > /tmp/t.log", wc, wh, []models.Target{tg(`C:\Users\ryan\AppData\Local\Temp\t.log`, "write")}},
		{"rm -rf build 2>nul", wc, wh, []models.Target{tg(`C:\Users\ryan\proj\build`, "delete")}},
		{"touch ~/a && mv a b", "/home/r/p", "/home/r",
			[]models.Target{tg("/home/r/a", "create"), tg("/home/r/p/b", "move"), tg("/home/r/p/a", "delete")}},
		{"D=~/x; cd \"$D\" && echo 1 >> log.txt 2>/dev/null", "/home/r/p", "/home/r",
			[]models.Target{tg("/home/r/x/log.txt", "append")}},
		{"cat > f.py <<'EOF'\nrm -rf /\nEOF\nchmod +x f.py", "/w", "/home/r",
			[]models.Target{tg("/w/f.py", "write"), tg("/w/f.py", "chmod")}},
		{"sudo -E tee -a /etc/hosts < x; rm $(ls)", "/w", "/home/r", []models.Target{tg("/etc/hosts", "append")}},
		{"rm -rf ~/.cache/theme*(N)", "/w", "/home/r", []models.Target{tg("/home/r/.cache/theme*", "delete")}},
		{"git checkout -- .", "/w", "/home/r", []models.Target{tg("/w", "git checkout")}},
		{"if [ x ]; then", "/w", "/home/r", nil}, // unparseable
	}
	for _, c := range cases {
		if got := Targets(c.cmd, c.cwd, c.home, nil); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %v\nwant %v", c.cmd, got, c.want)
		}
	}
}

func TestCustomCommands(t *testing.T) {
	custom := []models.CommandRule{
		{Command: "mytool clean", Action: "delete"},
		{Command: "deploy", Action: "write", Args: "last"},
		{Command: "wipe", Action: "delete", Args: "cwd"},
		{Command: "rm", Action: "trash"}, // overrides the built-in
	}
	cases := []struct {
		cmd  string
		want []models.Target
	}{
		{"mytool clean -v a b", []models.Target{tg("/w/a", "delete"), tg("/w/b", "delete")}},
		{"mytool build a", nil},
		{"deploy src dist", []models.Target{tg("/w/dist", "write")}},
		{"cd sub && wipe", []models.Target{tg("/w/sub", "delete")}},
		{"rm x", []models.Target{tg("/w/x", "trash")}},
	}
	for _, c := range cases {
		if got := Targets(c.cmd, "/w", "/home/r", custom); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %v\nwant %v", c.cmd, got, c.want)
		}
	}
}
