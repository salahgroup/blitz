package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"blitz/internal/client"
	"blitz/internal/proto"
	"blitz/internal/server"
	"blitz/internal/tlsutil"
	"blitz/internal/version"
)

const usage = `blitz - fast parallel file transfer and deploy over TLS

  blitz serve [-listen :7777] [-root DIR] [-token T] [-allow-exec] [-state DIR]
  blitz link  -public HOST[:PORT] [-token T] [-state DIR]
  blitz push  -addr HOST[:PORT] [-token T] [-fp SHA256] [-n 8] [-chunk MiB] [OPTIONS] LOCAL REMOTE
  blitz pull  -addr HOST[:PORT] [-token T] [-fp SHA256] [-n 8] [-chunk MiB] [OPTIONS] REMOTE LOCAL
  blitz exec  -addr HOST[:PORT] [-token T] [-fp SHA256] "command"
  blitz upgrade -addr HOST[:PORT] [-token T] [-fp SHA256] PROGRAM
  blitz version

Options of push and pull:
  -z               always compress (by default, only when the server is far away)
  -no-compress     never compress
  -c               compare contents instead of size and date
  -force           transfer even if size and date match
  -delete          also delete what the source does not have
  -exclude PATTERN skip matching files (repeatable), such as node_modules or '*.log'
  -dry-run         only show what would be done
  -verify          compare the copies with the originals at the end
  -bwlimit MiB     limit the speed, in MiB per second
  -whole           send changed files entirely, not only their differences
  -no-partial      do not keep interrupted files, nor resume them

An interrupted transfer resumes when the same command is run again.

The token can also be given through the BLITZ_TOKEN environment variable.
REMOTE paths are relative to the server's -root.`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	code := 0
	switch cmd {
	case "serve":
		err = cmdServe(ctx, args)
	case "link":
		err = cmdLink(args)
	case "push", "pull":
		err = cmdTransfer(ctx, cmd, args)
	case "version":
		fmt.Println("blitz", version.Number)
	case "upgrade":
		err = cmdUpgrade(ctx, args)
	case "exec":
		code, err = cmdExec(ctx, args)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "blitz:", proto.Printable(err.Error()))
		os.Exit(1)
	}
	os.Exit(code)
}

func tokenFlag(fs *flag.FlagSet, usage string) *string {
	t := fs.String("token", "", usage)
	*t = os.Getenv("BLITZ_TOKEN")
	return t
}

func stateFlag(fs *flag.FlagSet) *string {
	home, _ := os.UserHomeDir()
	return fs.String("state", filepath.Join(home, ".blitz-server"), "directory holding the TLS certificate")
}

func cmdServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", fmt.Sprintf(":%d", proto.DefaultPort), "address to listen on")
	root := fs.String("root", ".", "directory served to clients")
	token := tokenFlag(fs, "shared secret (generated if empty)")
	allowExec := fs.Bool("allow-exec", false, "allow clients to run shell commands")
	state := stateFlag(fs)
	fs.Parse(args)

	cert, err := tlsutil.LoadOrCreateCert(*state)
	if err != nil {
		return err
	}
	if *token == "" {
		b := make([]byte, 24)
		rand.Read(b)
		*token = hex.EncodeToString(b)
		fmt.Println("generated token:", *token)
	}
	if err := os.MkdirAll(*root, 0o755); err != nil {
		return err
	}
	ln, err := tls.Listen("tcp", *listen, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
	})
	if err != nil {
		return err
	}
	if len(*token) < 16 {
		fmt.Fprintln(os.Stderr, "warning: this token is short enough to be guessed, use at least 16 random characters")
	}
	server.Harden()
	srv := server.New(*root, *token, *allowExec)
	fmt.Printf("blitz listening on %s, root %s\nfingerprint: %s\n", ln.Addr(), srv.Root(), tlsutil.CertFingerprint(cert))
	return srv.Serve(ctx, ln)
}

func cmdLink(args []string) error {
	fs := flag.NewFlagSet("link", flag.ExitOnError)
	public := fs.String("public", "", "address clients use to reach this server, HOST[:PORT]")
	token := tokenFlag(fs, "shared secret")
	state := stateFlag(fs)
	fs.Parse(args)
	addr, err := client.NormalizeAddr(*public)
	if err != nil {
		return err
	}
	if *token == "" {
		return fmt.Errorf("-token is required")
	}
	cert, err := tlsutil.LoadOrCreateCert(*state)
	if err != nil {
		return err
	}
	fmt.Printf("blitz://%s@%s/?fp=%s\n", *token, addr, tlsutil.CertFingerprint(cert))
	return nil
}

func clientFlags(name string) (*flag.FlagSet, *client.Config, *int) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	c := &client.Config{}
	fs.StringVar(&c.Addr, "addr", "", "server HOST[:PORT]")
	fs.StringVar(&c.Token, "token", "", "shared secret")
	c.Token = os.Getenv("BLITZ_TOKEN")
	fs.StringVar(&c.Pin, "fp", "", "expected server certificate SHA-256 fingerprint (default: trust on first use)")
	fs.IntVar(&c.Conns, "n", 8, "parallel connections")
	return fs, c, fs.Int("chunk", 1, "chunk size in MiB")
}

func cmdTransfer(ctx context.Context, kind string, args []string) error {
	fs, c, chunk := clientFlags(kind)
	p := &client.Progress{}
	opt := client.Options{Progress: p, Log: func(s string) { fmt.Println(proto.Printable(s)) }}
	fs.BoolVar(&opt.Force, "force", false, "transfer even if size and date match")
	always := fs.Bool("z", false, "always compress")
	never := fs.Bool("no-compress", false, "never compress")
	fs.BoolVar(&opt.Checksum, "c", false, "compare contents instead of size and date")
	fs.BoolVar(&opt.Delete, "delete", false, "also delete what the source does not have")
	fs.BoolVar(&opt.DryRun, "dry-run", false, "only show what would be done")
	fs.BoolVar(&opt.Verify, "verify", false, "compare the copies with the originals at the end")
	fs.BoolVar(&opt.Whole, "whole", false, "send changed files entirely, not only their differences")
	fs.BoolVar(&opt.NoPartial, "no-partial", false, "do not keep interrupted files, nor resume them")
	fs.Func("exclude", "skip files matching this `pattern` (repeatable)", func(s string) error {
		opt.Exclude = append(opt.Exclude, s)
		return client.CheckPatterns(opt.Exclude)
	})
	limit := fs.Float64("bwlimit", 0, "limit the speed, in MiB per second")
	fs.Parse(args)
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: blitz %s [flags] SRC DST", kind)
	}
	if err := c.Normalize(*chunk); err != nil {
		return err
	}
	if *limit < 0 || *limit > 0 && *limit < 0.01 {
		return fmt.Errorf("-bwlimit must be at least 0.01")
	}
	if *always {
		opt.Compress = client.PackAlways
	} else if *never {
		opt.Compress = client.PackNever
	}
	opt.Limit = int64(*limit * (1 << 20))
	src, dst := fs.Arg(0), fs.Arg(1)
	start := time.Now()
	stop := showProgress(p, start)
	var err error
	if kind == "push" {
		if fi, e := os.Stat(src); e == nil && !fi.IsDir() && strings.HasSuffix(dst, "/") {
			dst = path.Join(dst, filepath.Base(src))
		}
		err = c.Upload(ctx, []client.Item{{Local: src, Remote: dst}}, opt)
	} else {
		if fi, e := os.Stat(dst); e == nil && fi.IsDir() {
			if s, e := c.DialContext(ctx); e == nil {
				if r, e := s.Stat(src); e == nil && !r.IsDir {
					dst = filepath.Join(dst, path.Base(src))
				}
				s.Close()
			}
		}
		err = c.Download(ctx, []client.Item{{Local: dst, Remote: src}}, opt)
	}
	stop()
	el := time.Since(start).Seconds()
	if opt.DryRun {
		fmt.Fprintf(os.Stderr, "\r%d files to transfer, %s, %d unchanged, %d to delete          \n", p.TotalFiles.Load(),
			proto.HumanBytes(float64(p.TotalBytes.Load())), p.Skipped.Load(), p.Deleted.Load())
		return err
	}
	sent := float64(p.Bytes.Load() - p.Reused.Load())
	line := fmt.Sprintf("%d files, %s in %.2fs (%s/s), %d unchanged", p.Files.Load(),
		proto.HumanBytes(sent), el, proto.HumanBytes(sent/el), p.Skipped.Load())
	if n := p.Reused.Load(); n > 0 {
		line += ", " + proto.HumanBytes(float64(n)) + " already there"
	}
	if n := p.Deleted.Load(); n > 0 {
		line += fmt.Sprintf(", %d deleted", n)
	}
	fmt.Fprintf(os.Stderr, "\r%s          \n", line)
	return err
}

func showProgress(p *client.Progress, start time.Time) func() {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tk := time.NewTicker(300 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-quit:
				return
			case <-tk.C:
				b, t := float64(p.Bytes.Load()), float64(p.TotalBytes.Load())
				if all := float64(p.ToCheck.Load()); all > 0 {
					fmt.Fprintf(os.Stderr, "\rchecking what is already there: %.0f%%          ", float64(p.Checked.Load())/all*100)
				} else if t > 0 {
					fmt.Fprintf(os.Stderr, "\r%5.1f%%  %s / %s  %s/s   ", b/t*100,
						proto.HumanBytes(b), proto.HumanBytes(t), proto.HumanBytes((b-float64(p.Reused.Load()))/time.Since(start).Seconds()))
				}
			}
		}
	}()
	return func() { close(quit); <-done }
}

func cmdUpgrade(ctx context.Context, args []string) error {
	fs, c, chunk := clientFlags("upgrade")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: blitz upgrade [flags] PROGRAM")
	}
	if err := c.Normalize(*chunk); err != nil {
		return err
	}
	v, err := c.Upgrade(ctx, fs.Arg(0), nil)
	if err == nil {
		fmt.Println("the server now runs blitz", v)
	}
	return err
}

func cmdExec(ctx context.Context, args []string) (int, error) {
	fs, c, chunk := clientFlags("exec")
	dir := fs.String("dir", "/", "remote directory to run in")
	fs.Parse(args)
	if fs.NArg() < 1 {
		return 1, fmt.Errorf("usage: blitz exec [flags] \"command\"")
	}
	if err := c.Normalize(*chunk); err != nil {
		return 1, err
	}
	return c.Run(ctx, *dir, strings.Join(fs.Args(), " "), os.Stdout)
}
