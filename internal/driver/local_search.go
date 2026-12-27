package driver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type globArgs struct {
	Path, Pattern string
}

type grepArgs struct {
	Path, Pattern, Include string
	IgnoreCase             bool `json:"ignore_case"`
}

func localGlob(ctx context.Context, dir string, a globArgs) (string, error) {
	if a.Pattern == "" || len(a.Pattern) > 1024 {
		return "", errors.New("provide a glob pattern of 1 to 1024 bytes")
	}
	pattern := strings.TrimPrefix(filepath.ToSlash(a.Pattern), "./")
	if path.IsAbs(pattern) || strings.HasPrefix(pattern, "~/") {
		return "", errors.New("put the search directory in path and use a relative pattern")
	}
	parts := strings.Split(pattern, "/")
	for _, part := range parts {
		if _, err := path.Match(part, ""); err != nil {
			return "", err
		}
	}
	return searchLocal(ctx, dir, a.Path, parts, nil, "")
}

// A lone basename is recursive. For path patterns, retry the most recent **
// with one more directory whenever the following components don't match.
func matchLocalGlob(parts []string, relative string) bool {
	if len(parts) == 1 {
		ok, _ := path.Match(parts[0], path.Base(relative))
		return ok
	}
	names := strings.Split(relative, "/")
	i, j, star, retry := 0, 0, -1, 0
	for j < len(names) {
		if i < len(parts) {
			if parts[i] == "**" {
				star, retry = i, j
				i++
				continue
			}
			if ok, _ := path.Match(parts[i], names[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		retry++
		i, j = star+1, retry
	}
	for i < len(parts) && parts[i] == "**" {
		i++
	}
	return i == len(parts)
}

func localGrep(ctx context.Context, dir string, a grepArgs) (string, error) {
	if a.Pattern == "" || len(a.Pattern) > 4096 {
		return "", errors.New("provide a regular expression of 1 to 4096 bytes")
	}
	if _, err := path.Match(a.Include, ""); err != nil {
		return "", err
	}
	if a.IgnoreCase {
		a.Pattern = "(?i)" + a.Pattern
	}
	re, err := regexp.Compile(a.Pattern)
	if err != nil {
		return "", err
	}
	return searchLocal(ctx, dir, a.Path, nil, re, a.Include)
}

func searchLocal(ctx context.Context, dir, base string, glob []string, re *regexp.Regexp, include string) (string, error) {
	if base == "" {
		base = "."
	}
	root, err := localPath(dir, base)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out strings.Builder
	matches, skipped := 0, 0
	add := func(s string) error {
		if matches == 200 || out.Len()+len(s)+1 > maxLocalOutput {
			out.WriteString("[results truncated]\n")
			return fs.SkipAll
		}
		out.WriteString(s)
		out.WriteByte('\n')
		matches++
		return nil
	}
	err = filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if name == root {
				return err
			}
			skipped++
			return nil
		}
		if grantFile(name) {
			return nil
		}
		if re == nil {
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			if name != root && matchLocalGlob(glob, filepath.ToSlash(rel)) {
				return add(name)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if include != "" {
			if ok, _ := path.Match(include, d.Name()); !ok {
				return nil
			}
		}
		text, err := readLocalText(name)
		if err != nil {
			if name == root {
				return err
			}
			skipped++
			return nil
		}
		line := 0
		for s := range strings.Lines(text) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			line++
			s = strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
			if re.MatchString(s) {
				if len(s) > 2048 {
					s = strings.ToValidUTF8(s[:2048], "�") + "…"
				}
				if err := add(fmt.Sprintf("%s:%d:%s", name, line, s)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return out.String(), err
	}
	if matches == 0 {
		out.WriteString("No matches.\n")
	}
	if skipped > 0 {
		fmt.Fprintf(&out, "[skipped %d inaccessible, binary or oversized entries]\n", skipped)
	}
	return out.String(), nil
}
