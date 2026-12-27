package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type localFunc func(context.Context, string, string) (string, error)

var localTools = []struct {
	name, description, schema string
	run                       localFunc
}{
	{"bash", "Run a noninteractive Bash command on the host. Returns combined stdout and stderr. Default timeout 60 seconds.",
		`{"type":"object","required":["command"],"properties":{"command":{"type":"string","minLength":1},"cwd":{"type":"string"},"timeout_seconds":{"type":"integer","minimum":1,"maximum":300}},"additionalProperties":false}`, localCall(localBash)},
	{"read", "Read a UTF-8 file up to 8 MiB. Offset is the first line (1-based), limit is the number of lines.",
		`{"type":"object","required":["path"],"properties":{"path":{"type":"string","minLength":1},"offset":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1}},"additionalProperties":false}`, localCall(localRead)},
	{"write", "Create or overwrite a UTF-8 file, creating parent directories as needed. Prefer edit for existing files.",
		`{"type":"object","required":["path","content"],"properties":{"path":{"type":"string","minLength":1},"content":{"type":"string"}},"additionalProperties":false}`, localCall(localWrite)},
	{"edit", "Replace an exact nonempty string in a UTF-8 file up to 8 MiB. Match must be unique unless replace_all is true.",
		`{"type":"object","required":["path","old_string","new_string"],"properties":{"path":{"type":"string","minLength":1},"old_string":{"type":"string","minLength":1},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"additionalProperties":false}`, localCall(localEdit)},
	{"glob", "Find files and directories under path (default current directory). Match a basename recursively or a relative slash-separated glob with ** for any depth.",
		`{"type":"object","required":["pattern"],"properties":{"pattern":{"type":"string","minLength":1},"path":{"type":"string"}},"additionalProperties":false}`, localCall(localGlob)},
	{"grep", "Search UTF-8 files up to 8 MiB for a Go regular expression. Path is a file or directory (default current directory). Optional include filters basenames by glob. Returns path:line:text.",
		`{"type":"object","required":["pattern"],"properties":{"pattern":{"type":"string","minLength":1},"path":{"type":"string"},"include":{"type":"string"},"ignore_case":{"type":"boolean"}},"additionalProperties":false}`, localCall(localGrep)},
}

func localCall[T any](run func(context.Context, string, T) (string, error)) localFunc {
	return func(ctx context.Context, dir, input string) (string, error) {
		var args T
		dec := json.NewDecoder(strings.NewReader(input))
		dec.DisallowUnknownFields()
		if dec.Decode(&args) != nil || dec.Decode(new(any)) != io.EOF {
			return "", errors.New("invalid local tool arguments")
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return run(ctx, dir, args)
	}
}

func localPath(dir, name string) (string, error) {
	if name == "" {
		return "", errors.New("path is required")
	}
	if name == "~" || strings.HasPrefix(name, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		name = filepath.Join(home, name[1:])
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	name = filepath.Clean(name)
	if grantFile(name) {
		return "", errors.New("private MCP grant file")
	}
	return name, nil
}

func grantFile(name string) bool {
	return strings.HasPrefix(filepath.Base(name), "bqbot-grant-") && strings.HasSuffix(name, ".json")
}

const maxLocalFile = 8 << 20
const maxLocalOutput = 64 << 10

func readLocalText(name string) (string, error) {
	info, err := os.Stat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxLocalFile {
		return "", errors.New("expected a regular text file up to 8 MiB")
	}
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxLocalFile+1))
	if err != nil {
		return "", err
	}
	s := string(b)
	if len(b) > maxLocalFile || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", errors.New("expected UTF-8 text up to 8 MiB")
	}
	return s, nil
}

type readArgs struct {
	Path          string
	Offset, Limit *int
}

func localRead(ctx context.Context, dir string, a readArgs) (string, error) {
	name, err := localPath(dir, a.Path)
	if err != nil {
		return "", err
	}
	if a.Offset != nil && *a.Offset < 1 || a.Limit != nil && *a.Limit < 1 {
		return "", errors.New("offset and limit must be positive")
	}
	s, err := readLocalText(name)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	line, count := 0, 0
	for part := range strings.SplitAfterSeq(s, "\n") {
		line++
		if a.Offset != nil && line < *a.Offset {
			continue
		}
		if a.Limit != nil && count == *a.Limit {
			break
		}
		if out.Len()+len(part) > maxLocalOutput {
			if out.Len() == 0 {
				out.WriteString(strings.ToValidUTF8(part[:maxLocalOutput], "�"))
				return out.String() + "\n[line truncated]", nil
			}
			fmt.Fprintf(&out, "\n[truncated; resume with offset %d]", line)
			break
		}
		out.WriteString(part)
		count++
	}
	return out.String(), ctx.Err()
}

type writeArgs struct {
	Path    string
	Content *string
}

func localWrite(ctx context.Context, dir string, a writeArgs) (string, error) {
	name, err := localPath(dir, a.Path)
	if err != nil {
		return "", err
	}
	if a.Content == nil {
		return "", errors.New("content is required")
	}
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return "", err
	}
	return saveLocalText(ctx, name, *a.Content)
}

type editArgs struct {
	Path string
	Old  string  `json:"old_string"`
	New  *string `json:"new_string"`
	All  bool    `json:"replace_all"`
}

func localEdit(ctx context.Context, dir string, a editArgs) (string, error) {
	name, err := localPath(dir, a.Path)
	if err != nil {
		return "", err
	}
	if a.Old == "" || a.New == nil {
		return "", errors.New("nonempty old_string and new_string are required")
	}
	before, err := readLocalText(name)
	if err != nil {
		return "", err
	}
	n := strings.Count(before, a.Old)
	if n == 0 || n > 1 && !a.All {
		return "", fmt.Errorf("found %d matches; provide one exact match or use replace_all", n)
	}
	if int64(len(before))+int64(n)*int64(len(*a.New)-len(a.Old)) > maxLocalFile {
		return "", errors.New("edit would exceed 8 MiB")
	}
	return saveLocalText(ctx, name, strings.ReplaceAll(before, a.Old, *a.New))
}

// Write beside the destination so cancellation or a short write leaves it intact.
func saveLocalText(ctx context.Context, name, text string) (string, error) {
	if strings.ContainsRune(text, 0) {
		return "", errors.New("expected text without NUL bytes")
	}
	mode := os.FileMode(0600)
	if info, err := os.Lstat(name); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("only regular files can be replaced")
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".bqbot-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(text); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(f.Name(), name); err != nil {
		return "", err
	}
	return fmt.Sprintf("Wrote %d bytes to %s", len(text), name), nil
}
