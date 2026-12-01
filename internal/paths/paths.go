// Package paths handles file paths from any machine. Paths come from whichever machine wrote the transcript, so their flavour
// (Windows or POSIX) is decided per path, not by the OS this runs on.
package paths

import (
	"path"
	"regexp"
	"strings"
)

var winRe = regexp.MustCompile(`^[A-Za-z]:[\\/]|^\\\\`)

func IsWin(p string) bool { return p != "" && winRe.MatchString(p) }

// winClean is ntpath.normpath: forward slashes to backslashes, drop "." and
// resolve "..", uppercase the drive letter.
func winClean(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	prefix, rest := "", p
	if len(p) >= 2 && p[1] == ':' {
		prefix, rest = strings.ToUpper(p[:1])+":", p[2:]
	} else if strings.HasPrefix(p, `\\`) { // UNC: \\server\share\rest
		parts := strings.SplitN(p[2:], `\`, 3)
		if len(parts) < 2 {
			return p
		}
		prefix, rest = `\\`+parts[0]+`\`+parts[1], ""
		if len(parts) == 3 {
			rest = `\` + parts[2]
		}
	}
	rooted := strings.HasPrefix(rest, `\`)
	var out []string
	for _, c := range strings.Split(rest, `\`) {
		switch c {
		case "", ".":
		case "..":
			if len(out) > 0 && out[len(out)-1] != ".." {
				out = out[:len(out)-1]
			} else if !rooted {
				out = append(out, "..")
			}
		default:
			out = append(out, c)
		}
	}
	s := strings.Join(out, `\`)
	if rooted {
		s = `\` + s
	}
	if prefix+s == "" {
		return "."
	}
	return prefix + s
}

// Norm cleans a path in its own flavour.
func Norm(p string) string {
	if p == "" {
		return p
	}
	if IsWin(p) {
		return winClean(p)
	}
	return path.Clean(p)
}

func Tilde(p, home string) string {
	if home != "" && (p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)) {
		return home + p[1:]
	}
	return p
}

var gitBashDrive = regexp.MustCompile(`^/(?:cygdrive/)?([A-Za-z])(?:/|$)`)

// FirstNonEmpty returns the first non-empty string.
func FirstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// Resolve turns a path as written in a shell command into an absolute path.
func Resolve(p, cwd, home string, win bool) string {
	p = Tilde(p, home)
	if win {
		// Git Bash / Cygwin spellings: /c/Users/x, /cygdrive/c/x, /tmp/x
		if m := gitBashDrive.FindStringSubmatch(p); m != nil {
			p = strings.ToUpper(m[1]) + `:\` + strings.TrimLeft(p[len(m[0]):], "/")
		} else if strings.HasPrefix(p, "/tmp/") && home != "" {
			p = home + `\AppData\Local\Temp\` + p[5:]
		}
		if !IsWin(p) {
			base := FirstNonEmpty(cwd, home, `C:\`)
			if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
				if len(base) >= 2 && base[1] == ':' {
					p = base[:2] + p // rooted: keep the drive
				}
			} else {
				p = base + `\` + p
			}
		}
	} else if !strings.HasPrefix(p, "/") {
		p = FirstNonEmpty(cwd, home, "/") + "/" + p
	}
	return Norm(p)
}

var homeRe = regexp.MustCompile(`(?i)^(/home/[^/]+|/Users/[^/]+|/root|[A-Z]:\\Users\\[^\\]+)`)

// GuessHome finds a home directory in a list of paths.
func GuessHome(paths []string) string {
	for _, c := range paths {
		if m := homeRe.FindString(c); m != "" {
			return m
		}
	}
	return ""
}
