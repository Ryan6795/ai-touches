package paths

import "testing"

func TestNorm(t *testing.T) {
	for in, want := range map[string]string{
		`c:/Users/x/../y\.\z.txt`: `C:\Users\y\z.txt`,
		`\\srv\share\a\..\b`:      `\\srv\share\b`,
		"/home/r/./a//b/../c":     "/home/r/a/c",
	} {
		if got := Norm(in); got != want {
			t.Errorf("norm(%q) = %q, want %q", in, got, want)
		}
	}
}
