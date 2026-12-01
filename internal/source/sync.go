package source

// SSH sources mirror the remote transcripts into the cache dir, fetching
// only bytes appended since the last sync. The remote side is this same
// binary's `agent` subcommand (agent.go): copied over once when the remote
// OS/arch matches, otherwise an `ai-touches` already on the remote's PATH.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ai-touch-tracker/internal/models"
)

const onPath = "ai-touches agent"

func (s *Source) ssh(ctx context.Context, remote string, stdin io.Reader) ([]byte, error) {
	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15"}
	if s.Port != 0 {
		args = append(args, "-p", fmt.Sprint(s.Port))
	}
	cmd := exec.CommandContext(ctx, "ssh", append(args, s.Host, remote)...)
	cmd.Stdin = stdin
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("ssh not found: install an OpenSSH client")
	case ctx.Err() != nil:
		return nil, errors.New("ssh timed out")
	case err != nil:
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		if msg := strings.TrimSpace(lines[len(lines)-1]); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return out, nil
}

var selfHash = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

var unameArch = map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}

// agent works out how to run the helper on the remote, copying this binary
// there if the remote can run it.
func (s *Source) agent(ctx context.Context) (string, error) {
	s.mu.Lock()
	cmd := s.agentCmd
	s.mu.Unlock()
	if cmd != "" {
		return cmd, nil
	}
	cmd = onPath // Windows, or a different OS/CPU: installed there by hand
	out, err := s.ssh(ctx, "uname -sm", nil)
	f := strings.Fields(strings.ToLower(string(out)))
	if err == nil && selfHash != "" && len(f) == 2 && f[0] == runtime.GOOS && unameArch[f[1]] == runtime.GOARCH {
		p := ".cache/ai-touch-tracker/agent-" + selfHash
		out, err := s.ssh(ctx, fmt.Sprintf(`sh -c 'test -x %s && echo ok || echo need'`, p), nil)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(string(out)) != "ok" {
			exe, _ := os.Executable()
			bin, err := os.Open(exe)
			if err != nil {
				return "", err
			}
			defer bin.Close()
			if _, err := s.ssh(ctx, fmt.Sprintf(`sh -c 'mkdir -p .cache/ai-touch-tracker && rm -f .cache/ai-touch-tracker/agent-* && cat > %[1]s.tmp && chmod +x %[1]s.tmp && mv %[1]s.tmp %[1]s'`, p), bin); err != nil {
				return "", fmt.Errorf("copying helper to %s: %v", s.Host, err)
			}
		}
		cmd = p + " agent"
	}
	s.mu.Lock()
	s.agentCmd = cmd
	s.mu.Unlock()
	return cmd, nil
}

func (s *Source) call(req models.AgentRequest, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd, err := s.agent(ctx)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(req)
	out, err := s.ssh(ctx, cmd, bytes.NewReader(append(b, '\n')))
	if err != nil && cmd == onPath {
		err = fmt.Errorf("%v (the remote needs ai-touches on its PATH: build it for that machine and copy it there)", err)
	}
	return out, err
}

func (s *Source) callJSON(req models.AgentRequest, v any, timeout time.Duration) error {
	out, err := s.call(req, timeout)
	if err != nil {
		return err
	}
	return readJSONLine(bufio.NewReader(bytes.NewReader(out)), v)
}

func readJSONLine(r *bufio.Reader, v any) error {
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return err
	}
	return json.Unmarshal(line, v)
}

// sync brings the mirror up to date and refreshes file states.
func (s *Source) sync() error {
	have := map[string]int64{}
	unlock := s.ReadMirror()
	for _, f := range Transcripts(s.Root) {
		if st, err := os.Stat(f); err == nil {
			rel, _ := filepath.Rel(s.Root, f)
			have[filepath.ToSlash(rel)] = st.Size()
		}
	}
	unlock()
	s.mu.Lock()
	stat := make([]string, 0, len(s.paths))
	for p := range s.paths {
		stat = append(stat, p)
	}
	s.mu.Unlock()

	out, err := s.call(models.AgentRequest{Op: "sync", Root: s.RemoteRoot, Have: have, Stat: stat}, 15*time.Minute)
	if err != nil {
		return err
	}
	r := bufio.NewReader(bytes.NewReader(out))
	var hdr models.SyncHeader
	if err := readJSONLine(r, &hdr); err != nil {
		return fmt.Errorf("bad reply from %s: %v", s.Host, err)
	}
	s.mirror.Lock()
	defer s.mirror.Unlock()
	for i := 0; i < hdr.Count; i++ {
		var c models.Chunk
		if err := readJSONLine(r, &c); err != nil {
			return err
		}
		data := make([]byte, c.Len)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		if err := s.write(c, data); err != nil {
			return err
		}
	}
	keep := map[string]bool{}
	for _, f := range hdr.Files {
		keep[f] = true
	}
	for rel := range have {
		if !keep[rel] {
			os.Remove(filepath.Join(s.Root, filepath.FromSlash(rel)))
		}
	}
	s.mu.Lock()
	s.states = hdr.States
	if !s.homeFixed {
		s.home = hdr.Home
	}
	s.mu.Unlock()
	if !hdr.Exists {
		return fmt.Errorf("no Claude Code history at %s on %s", hdr.Root, s.Host)
	}
	return nil
}

// write applies one chunk to the mirror.
func (s *Source) write(c models.Chunk, data []byte) error {
	parts := strings.Split(c.Rel, "/")
	for _, x := range parts {
		if x == "" || x == "." || x == ".." || strings.ContainsAny(x, `:\`) {
			return nil // never write outside the mirror
		}
	}
	dest := filepath.Join(append([]string{s.Root}, parts...)...)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if c.Off > 0 {
		if st, err := os.Stat(dest); err != nil || st.Size() != c.Off {
			os.Remove(dest) // out of step: refetch the whole file next time
			return nil
		}
		flag = os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(dest, flag, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// SyncLoop keeps an SSH source's mirror fresh. reload re-reads transcripts
// so newly mentioned files get stat'ed straight away.
func (s *Source) SyncLoop(every time.Duration, reload func()) {
	for {
		s.setSyncing(true)
		err := s.sync()
		if err == nil {
			reload()
			if s.unstatted() {
				err = s.sync()
			}
		}
		s.mu.Lock()
		s.syncing = false
		if err != nil {
			s.err = err.Error() // keep the last good mirror; show the error in the page
		} else {
			s.err, s.lastSync = "", float64(time.Now().UnixNano())/1e9
		}
		s.mu.Unlock()
		time.Sleep(every)
	}
}

func (s *Source) setSyncing(v bool) {
	s.mu.Lock()
	s.syncing = v
	s.mu.Unlock()
}

func (s *Source) unstatted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.paths {
		if _, ok := s.states[p]; !ok {
			return true
		}
	}
	return false
}
