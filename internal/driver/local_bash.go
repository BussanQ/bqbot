package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type bashArgs struct {
	Command, Cwd string
	Timeout      *int `json:"timeout_seconds"`
}

// Keep draining the pipe after the preview fills so large output cannot block Bash.
type localOutput struct {
	buf       strings.Builder
	truncated bool
}

func (o *localOutput) Write(p []byte) (int, error) {
	n := min(len(p), maxLocalOutput-o.buf.Len())
	o.buf.Write(p[:n])
	o.truncated = o.truncated || n < len(p)
	return len(p), nil
}

func localBash(ctx context.Context, dir string, a bashArgs) (string, error) {
	if strings.TrimSpace(a.Command) == "" {
		return "", errors.New("command is required")
	}
	if a.Cwd != "" {
		var err error
		dir, err = localPath(dir, a.Cwd)
		if err != nil {
			return "", err
		}
	}
	seconds := 60
	if a.Timeout != nil {
		seconds = *a.Timeout
	}
	if seconds < 1 || seconds > 300 {
		return "", errors.New("timeout_seconds must be between 1 and 300")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", a.Command)
	cmd.Dir = dir
	// Do not forward the service environment, API keys or shell startup hooks.
	cmd.Env = []string{"PWD=" + dir}
	for _, key := range []string{"HOME", "USER", "LOGNAME", "TMPDIR", "PATH", "LANG", "LC_ALL", "TERM", "SystemRoot", "USERPROFILE", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	configureLocalProcess(cmd)
	cmd.WaitDelay = time.Second
	var out localOutput
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	output := strings.ToValidUTF8(out.buf.String(), "�")
	if out.truncated {
		output += "\n[output truncated]"
	}
	if ctx.Err() == context.DeadlineExceeded {
		return output, fmt.Errorf("bash timed out after %d seconds", seconds)
	}
	if ctx.Err() != nil {
		return output, ctx.Err()
	}
	if err == nil && output == "" {
		output = "Exit code 0"
	}
	return output, err
}
