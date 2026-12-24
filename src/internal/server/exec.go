package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"blitz/internal/proto"
)

var errHangUp = errors.New("command finished")

func (s *Server) exec(dir, cmdline string, in *proto.Reader, out *proto.Writer) error {
	if !s.allowExec {
		return fail(out, errors.New("commands are disabled on this server (start it with -allow-exec)"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := exec.CommandContext(ctx, "sh", "-c", cmdline)
	if runtime.GOOS == "windows" {
		c = exec.CommandContext(ctx, "cmd", "/C", cmdline)
	}
	c.Dir = s.resolve(dir)
	c.WaitDelay = 2 * time.Second
	c.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(strings.ToUpper(v), "BLITZ_TOKEN=") })
	killTree(c)
	w := &frames{out: out}
	c.Stdout, c.Stderr = w, w
	if err := c.Start(); err != nil {
		return fail(out, err)
	}
	w.started()
	go func() {
		in.R.Peek(1)
		cancel()
	}()
	err := c.Wait()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		code = -1
	}
	w.end(code)
	return errHangUp
}
