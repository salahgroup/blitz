//go:build windows

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"blitz/internal/client"
	"blitz/internal/version"
)

const (
	releases   = "https://github.com/salahgroup/blitz/releases"
	setupLimit = 200 << 20
	setupDir   = "blitz-setup-"
)

type updater struct {
	base    string
	client  *http.Client
	allowed func(*url.URL) bool
	run     func(setup string) error
	quit    func()

	latest  string
	busy    bool
	percent int
}

func fromGitHub(u *url.URL) bool {
	h := u.Hostname()
	return u.Scheme == "https" && u.Port() == "" && (h == "github.com" || strings.HasSuffix(h, ".githubusercontent.com"))
}

func newUpdater() *updater {
	u := &updater{base: releases, allowed: fromGitHub}
	u.client = &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !u.allowed(r.URL) {
			return errors.New("unexpected address")
		}
		return nil
	}}
	u.run = func(setup string) error {
		return exec.Command(setup, "/SILENT", "/SP-", "/NORESTART", "/RELAUNCH=1").Start()
	}
	return u
}

func (u *updater) find(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "HEAD", u.base+"/latest", nil)
	if err != nil {
		return "", err
	}
	direct := *u.client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := direct.Do(r)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	v, ok := strings.CutPrefix(res.Header.Get("Location"), u.base+"/tag/v")
	if !ok || !version.Valid(v) {
		return "", errors.New("no release found")
	}
	return v, nil
}

func (u *updater) get(ctx context.Context, name, v string, w io.Writer, limit int64, progress func(done, total int64)) error {
	r, err := http.NewRequestWithContext(ctx, "GET", u.base+"/download/v"+v+"/"+name, nil)
	if err != nil {
		return err
	}
	res, err := u.client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", name, res.Status)
	}
	if res.ContentLength > limit {
		return errors.New("the update is too large")
	}
	body := io.LimitReader(res.Body, limit+1)
	done := int64(0)
	n, err := io.Copy(w, readerFunc(func(p []byte) (int, error) {
		k, err := body.Read(p)
		done += int64(k)
		if progress != nil {
			progress(done, res.ContentLength)
		}
		return k, err
	}))
	if err == nil && n > limit {
		err = errors.New("the update is too large")
	}
	return err
}

func (u *updater) fetch(ctx context.Context, v string, progress func(done, total int64)) (string, error) {
	name := "Blitz-Setup-" + v + ".exe"
	var sums strings.Builder
	if err := u.get(ctx, "SHA256SUMS.txt", v, &sums, 64<<10, nil); err != nil {
		return "", err
	}
	want := ""
	for _, l := range strings.Split(sums.String(), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[1] == name {
			want = f[0]
		}
	}
	if len(want) != 2*sha256.Size {
		return "", errors.New("the update has no checksum")
	}
	dir, err := os.MkdirTemp("", setupDir)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, name)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		h := sha256.New()
		err = u.get(ctx, name, v, io.MultiWriter(f, h), setupLimit, progress)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && hex.EncodeToString(h.Sum(nil)) != strings.ToLower(want) {
			err = errors.New("the update arrived damaged")
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return file, nil
}

func cleanSetups() {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), setupDir+"*"))
	for _, d := range old {
		os.RemoveAll(d)
	}
}

func installed() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "unins000.exe"))
	return err == nil
}

func (a *App) checkUpdates() {
	for {
		a.mu.Lock()
		off := a.store.Settings.NoUpdates
		a.mu.Unlock()
		if !off {
			if v, err := a.up.find(context.Background()); err == nil {
				a.mu.Lock()
				a.up.latest = v
				a.mu.Unlock()
			}
		}
		time.Sleep(6 * time.Hour)
	}
}

func (a *App) newVersion() string {
	if a.store.Settings.NoUpdates || !version.Newer(a.up.latest, version.Number) {
		return ""
	}
	return a.up.latest
}

func (a *App) update(ctx context.Context) error {
	if a.Busy() {
		return badRequest{"un transfert ou un fichier est en cours : attends qu'il se termine"}
	}
	a.mu.Lock()
	v := a.newVersion()
	if v == "" || a.up.busy {
		a.mu.Unlock()
		return badRequest{"aucune mise à jour à installer"}
	}
	a.up.busy, a.up.percent = true, 0
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.up.busy = false
		a.mu.Unlock()
	}()
	setup, err := a.up.fetch(ctx, v, func(done, total int64) {
		if total > 0 {
			a.mu.Lock()
			a.up.percent = int(done * 100 / total)
			a.mu.Unlock()
		}
	})
	if err != nil {
		return err
	}
	if a.Busy() {
		os.RemoveAll(filepath.Dir(setup))
		return badRequest{"un transfert vient de commencer : attends qu'il se termine"}
	}
	if err := a.up.run(setup); err != nil {
		return err
	}
	if a.up.quit != nil {
		a.up.quit()
	}
	return nil
}

func (a *App) OnQuit(f func()) { a.up.quit = f }

func (a *App) serverInfo(ctx context.Context, s *Site) (any, error) {
	a.mu.Lock()
	cfg := a.config(s)
	a.mu.Unlock()
	i, err := cfg.Info(ctx)
	if err != nil {
		return nil, err
	}
	old := version.Valid(version.Number) && (i.Version == "" || version.Newer(version.Number, i.Version))
	return map[string]any{"version": i.Version, "mine": version.Number, "old": old, "auto": old && i.Upgrade != "" && serverProgram(i) != ""}, nil
}

func serverProgram(i client.ServerInfo) string {
	dir := serverDir()
	if dir == "" || i.System != "linux-amd64" && i.System != "linux-arm64" {
		return ""
	}
	p := filepath.Join(dir, "blitz-"+i.System)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

func (a *App) upgradeServer(ctx context.Context, s *Site) (any, error) {
	if a.Busy() {
		return nil, badRequest{"un transfert ou un fichier est en cours : attends qu'il se termine"}
	}
	a.mu.Lock()
	cfg := a.config(s)
	a.mu.Unlock()
	i, err := cfg.Info(ctx)
	if err != nil {
		return nil, err
	}
	p := serverProgram(i)
	if p == "" || i.Upgrade == "" {
		return nil, badRequest{"ce serveur ne peut pas se mettre à jour seul"}
	}
	v, err := cfg.Upgrade(ctx, p, nil)
	return map[string]string{"version": v}, err
}
