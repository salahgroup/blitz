//go:build windows

package app

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"blitz/internal/client"
	"blitz/internal/proto"
)

type edit struct {
	ID     int    `json:"id"`
	Site   string `json:"site"`
	Remote string `json:"remote"`
	State  string `json:"state"`
	Error  string `json:"error"`
	Saves  int    `json:"saves"`

	local string
	stop  context.CancelFunc
}

var viewable = map[string]bool{}

func init() {
	for _, e := range strings.Fields(`png jpg jpeg gif webp bmp ico tif tiff avif heic pdf mp3 wav ogg flac m4a
		mp4 mkv webm mov avi zip 7z rar gz tar docx xlsx pptx odt ods odp`) {
		viewable["."+e] = true
	}
}

func plainName(n string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune(" .-_+~#@[]{}'$", r) {
			return r
		}
		return '_'
	}, n)
}

func (a *App) openRemote(ctx context.Context, s *Site, remote string) error {
	a.mu.Lock()
	for _, e := range a.edits {
		if e.Site == s.ID && e.Remote == remote {
			local := e.local
			a.mu.Unlock()
			return a.launch(local)
		}
	}
	cfg := a.config(s)
	a.mu.Unlock()

	dir, err := os.MkdirTemp(a.tmp, "e")
	if err != nil {
		return err
	}
	local, err := client.SafeJoin(dir, plainName(path.Base(remote)))
	if err != nil {
		return err
	}
	if err := cfg.Download(ctx, []client.Item{{Local: local, Remote: remote}}, client.Options{}); err != nil {
		return err
	}
	if viewable[strings.ToLower(filepath.Ext(local))] {
		markFromInternet(local)
		return a.launch(local)
	}
	var base proto.Entry
	if err := a.pool(s).Do(true, func(c *client.Session) (err error) { base, err = c.Stat(remote); return }); err != nil {
		return err
	}
	wctx, stop := context.WithCancel(context.Background())
	a.mu.Lock()
	a.nextEdit++
	e := &edit{ID: a.nextEdit, Site: s.ID, Remote: remote, State: "open", local: local, stop: stop}
	a.edits = append(a.edits, e)
	a.mu.Unlock()
	go a.watch(wctx, s, e, base)
	return a.launch(local)
}

func (a *App) launch(local string) error {
	if viewable[strings.ToLower(filepath.Ext(local))] {
		return shellOpen(local)
	}
	a.mu.Lock()
	editor := a.store.Settings.Editor
	a.mu.Unlock()
	if editor == "" {
		editor = "notepad.exe"
	}
	if err := openWith(editor, local); err != nil {
		return fmt.Errorf("impossible de lancer l'éditeur « %s » : vérifie-le dans les réglages", editor)
	}
	return nil
}

func (a *App) watch(ctx context.Context, s *Site, e *edit, base proto.Entry) {
	set := func(state, err string) {
		a.mu.Lock()
		e.State, e.Error = state, err
		if state == "open" {
			e.Saves++
		}
		a.mu.Unlock()
	}
	last, _ := os.Stat(e.local)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(700 * time.Millisecond):
		}
		fi, err := os.Stat(e.local)
		if err != nil || last != nil && fi.ModTime().Equal(last.ModTime()) && fi.Size() == last.Size() {
			continue
		}
		time.Sleep(300 * time.Millisecond)
		if again, err := os.Stat(e.local); err != nil || again.Size() != fi.Size() || !again.ModTime().Equal(fi.ModTime()) {
			continue
		}
		set("sending", "")
		var now proto.Entry
		err = a.pool(s).Do(true, func(c *client.Session) (err error) { now, err = c.Stat(e.Remote); return })
		if err == nil && (now.Mtime != base.Mtime || now.Size != base.Size) {
			set("error", "modifié entre-temps sur le serveur : ta version n'a pas été envoyée")
			last = fi
			continue
		}
		if err == nil || proto.IsRemote(err) {
			a.mu.Lock()
			cfg := a.config(s)
			a.mu.Unlock()
			err = cfg.Upload(ctx, []client.Item{{Local: e.local, Remote: e.Remote}}, client.Options{Force: true})
		}
		if err == nil {
			err = a.pool(s).Do(true, func(c *client.Session) (err error) { base, err = c.Stat(e.Remote); return })
		}
		if err != nil {
			set("error", french(err)+" (nouvel essai dans quelques secondes)")
			time.Sleep(3 * time.Second)
			continue
		}
		last = fi
		set("open", "")
	}
}
