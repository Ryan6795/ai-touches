package source

// The remote side of an SSH source (`ai-touches agent`), plus the local
// file helpers it shares with this machine's source.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/paths"
)

const MaxText = 200_000 // cap on file contents returned

// Transcripts lists the .jsonl files under root.
func Transcripts(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func LocalState(p string) models.State {
	st, err := os.Stat(p)
	if err != nil {
		return models.Missing()
	}
	return models.Present(float64(st.ModTime().UnixNano())/1e9, st.Size(), st.IsDir())
}

func ReadCurrent(p string) models.Current {
	st, err := os.Stat(p)
	if err != nil {
		return models.Unavailable(err.Error())
	}
	if st.IsDir() {
		ents, _ := os.ReadDir(p)
		names := []string{}
		for _, e := range ents[:min(len(ents), 500)] {
			names = append(names, e.Name())
		}
		return models.Current{Dir: names}
	}
	f, err := os.Open(p)
	if err != nil {
		return models.Unavailable(err.Error())
	}
	defer f.Close()
	raw, _ := io.ReadAll(io.LimitReader(f, MaxText+1))
	if bytes.IndexByte(raw[:min(len(raw), 8000)], 0) >= 0 {
		return models.Current{Binary: true, Size: st.Size()}
	}
	text := strings.ToValidUTF8(string(raw[:min(len(raw), MaxText)]), "�")
	return models.Current{Text: &text, Truncated: len(raw) > MaxText}
}

// RunAgent answers one AgentRequest from stdin.
func RunAgent() error {
	var req models.AgentRequest
	if err := readJSONLine(bufio.NewReader(os.Stdin), &req); err != nil {
		return err
	}
	w := bufio.NewWriterSize(os.Stdout, 1<<20)
	defer w.Flush()
	enc := json.NewEncoder(w) // one value per line
	enc.SetEscapeHTML(false)
	switch req.Op {
	case "cat":
		return enc.Encode(ReadCurrent(req.Path))
	case "sync":
		return agentSync(req, w, enc)
	}
	return fmt.Errorf("unknown op %q", req.Op)
}

func agentSync(req models.AgentRequest, w io.Writer, enc *json.Encoder) error {
	root := req.Root
	if root == "" {
		root = filepath.Join(paths.FirstNonEmpty(os.Getenv("CLAUDE_CONFIG_DIR"), "~/.claude"), "projects")
	}
	root, _ = filepath.Abs(expandUser(root))
	type send struct {
		full string
		c    models.Chunk
	}
	var sends []send
	files := []string{}
	for _, full := range Transcripts(root) {
		st, err := os.Stat(full)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(root, full)
		rel = filepath.ToSlash(rel)
		files = append(files, rel)
		if h, ok := req.Have[rel]; !ok || h != st.Size() {
			off := int64(0)
			if ok && h < st.Size() {
				off = h
			}
			sends = append(sends, send{full, models.Chunk{Rel: rel, Off: off, Len: st.Size() - off}})
		}
	}
	states := map[string]models.State{}
	for _, p := range req.Stat {
		states[p] = LocalState(p)
	}
	home, _ := os.UserHomeDir()
	_, err := os.Stat(root)
	if err := enc.Encode(models.SyncHeader{Home: home, Root: root, Exists: err == nil, Files: files,
		States: states, Count: len(sends)}); err != nil {
		return err
	}
	for _, s := range sends {
		var data []byte
		if f, err := os.Open(s.full); err == nil {
			f.Seek(s.c.Off, io.SeekStart)
			data, _ = io.ReadAll(io.LimitReader(f, s.c.Len))
			f.Close()
		}
		s.c.Len = int64(len(data)) // the file may have changed since we stat'ed it
		if err := enc.Encode(s.c); err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return nil
}
