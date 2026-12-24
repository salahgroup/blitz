//go:build windows

package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"blitz/internal/client"
	"blitz/internal/proto"
	"blitz/internal/tlsutil"
	"blitz/internal/version"
)

//go:embed web
var webFiles embed.FS

const browseConns = 3

type App struct {
	mu       sync.Mutex
	store    *store
	pools    map[string]*client.Pool
	jobs     []*job
	edits    []*edit
	nextJob  int
	nextEdit int
	tmp      string

	key  string
	host string
	srv  *http.Server
	up   *updater
}

func New(configPath string) (*App, error) {
	st, err := openStore(configPath)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "blitz-")
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := make([]byte, 24)
	rand.Read(b)
	a := &App{store: st, pools: map[string]*client.Pool{}, tmp: tmp,
		key: hex.EncodeToString(b), host: ln.Addr().String(), up: newUpdater()}
	a.srv = &http.Server{Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second}
	go a.srv.Serve(ln)
	go a.meter()
	if installed() && version.Valid(version.Number) {
		cleanSetups()
		go a.checkUpdates()
	}
	return a, nil
}

func (a *App) URL() string { return "http://" + a.host + "/#" + a.key }

func (a *App) Busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.jobs {
		if j.status == jobRunning || j.status == jobQueued {
			return true
		}
	}
	for _, e := range a.edits {
		if e.State != "open" {
			return true
		}
	}
	return false
}

func (a *App) Close() {
	a.mu.Lock()
	for _, j := range a.jobs {
		if j.cancel != nil {
			j.cancel()
		}
	}
	for _, e := range a.edits {
		e.stop()
	}
	a.mu.Unlock()
	a.srv.Close()
	os.RemoveAll(a.tmp)
}

func (a *App) config(s *Site) *client.Config {
	return &client.Config{Addr: s.Addr, Token: s.token, Pin: s.Pin, Conns: a.store.Settings.Conns, Chunk: 1 << 20}
}

func (a *App) compress() client.Packing {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]client.Packing{"always": client.PackAlways, "never": client.PackNever}[a.store.Settings.Compress]
}

func (a *App) pool(s *Site) *client.Pool {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.pools[s.ID]
	if p == nil {
		p = client.NewPool(a.config(s), browseConns)
		a.pools[s.ID] = p
	}
	return p
}

func serverDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Join(filepath.Dir(exe), "server")
	if _, err := os.Stat(filepath.Join(dir, "install.sh")); err != nil {
		return ""
	}
	return dir
}

type badRequest struct{ msg string }

func (e badRequest) Error() string { return e.msg }

func post[T any](a *App, mux *http.ServeMux, route string, fn func(ctx context.Context, in T) (any, error)) {
	mux.HandleFunc("POST /api/"+route, func(w http.ResponseWriter, r *http.Request) {
		var in T
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		out, err := fn(r.Context(), in)
		reply(w, out, err)
	})
}

func reply(w http.ResponseWriter, out any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		out = map[string]string{"error": french(err)}
	} else if out == nil {
		out = struct{}{}
	}
	json.NewEncoder(w).Encode(out)
}

type fileView struct {
	Name  string `json:"name"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Mode  uint32 `json:"mode"`
}

type listing struct {
	Path   string     `json:"path"`
	Parent string     `json:"parent"`
	Files  []fileView `json:"files"`
	Places []place    `json:"places,omitempty"`
}

func (a *App) site(id string) (*Site, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.store.site(id); s != nil {
		return s, nil
	}
	return nil, badRequest{"ce serveur n'existe plus"}
}

func validName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") {
		return badRequest{"ce nom n'est pas valide"}
	}
	return nil
}

func onSite[T interface{ siteID() string }](a *App, mux *http.ServeMux, route string, fn func(ctx context.Context, s *Site, in T) (any, error)) {
	post(a, mux, route, func(ctx context.Context, in T) (any, error) {
		s, err := a.site(in.siteID())
		if err != nil {
			return nil, err
		}
		return fn(ctx, s, in)
	})
}

type onS struct {
	Site string `json:"site"`
}

func (o onS) siteID() string { return o.Site }

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	web, _ := fs.Sub(webFiles, "web")
	mux.Handle("GET /", http.FileServerFS(web))
	a.siteRoutes(mux)
	a.localRoutes(mux)
	a.remoteRoutes(mux)
	a.jobRoutes(mux)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		if r.Host != a.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Blitz-Key")), []byte(a.key)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *App) siteRoutes(mux *http.ServeMux) {
	type siteView struct {
		Site
		Secret string `json:"secret,omitempty"`
	}
	post(a, mux, "state", func(_ context.Context, _ struct{}) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		sites, jobs, edits := []siteView{}, []jobView{}, []edit{}
		for _, s := range a.store.Sites {
			sites = append(sites, siteView{Site: *s})
		}
		for _, j := range a.jobs {
			jobs = append(jobs, j.view())
		}
		for _, e := range a.edits {
			edits = append(edits, *e)
		}
		return map[string]any{"sites": sites, "jobs": jobs, "edits": edits, "settings": a.store.Settings, "last": a.store.Last, "serverDir": serverDir(),
			"version": version.Number, "update": a.newVersion(), "updating": a.up.busy, "percent": a.up.percent}, nil
	})
	post(a, mux, "update", func(ctx context.Context, _ struct{}) (any, error) { return nil, a.update(ctx) })
	onSite(a, mux, "server/info", func(ctx context.Context, s *Site, _ onS) (any, error) { return a.serverInfo(ctx, s) })
	onSite(a, mux, "server/upgrade", func(ctx context.Context, s *Site, _ onS) (any, error) { return a.upgradeServer(ctx, s) })
	post(a, mux, "settings", func(_ context.Context, in Settings) (any, error) {
		in.fix()
		a.mu.Lock()
		defer a.mu.Unlock()
		a.store.Settings = in
		a.pump()
		return nil, a.store.save()
	})
	post(a, mux, "site/save", func(ctx context.Context, in struct{ ID, Name, Link, Addr, Token, Pin string }) (any, error) {
		in.Token = strings.TrimSpace(in.Token)
		in.Pin = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(in.Pin), ":", ""))
		if strings.TrimSpace(in.Link) != "" {
			addr, token, pin, err := parseLink(in.Link)
			if err != nil {
				return nil, err
			}
			in.Addr, in.Token = addr, token
			if pin != "" {
				in.Pin = pin
			}
		}
		if strings.TrimSpace(in.Addr) == "" {
			return nil, badRequest{"indique le lien de connexion ou l'adresse du serveur"}
		}
		addr, err := client.NormalizeAddr(in.Addr)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		old := a.store.site(in.ID)
		if old != nil && in.Token == "" {
			in.Token = old.token
		}
		a.mu.Unlock()
		if in.Token == "" {
			return nil, badRequest{"le jeton manque"}
		}
		if in.Pin == "" {
			fp, err := tlsutil.Probe(addr)
			if err != nil {
				return nil, err
			}
			return map[string]string{"trust": fp}, nil
		}
		s := &Site{ID: in.ID}
		if old != nil {
			cp := *old
			s = &cp
		} else {
			b := make([]byte, 6)
			rand.Read(b)
			s.ID = hex.EncodeToString(b)
		}
		changed := old == nil || s.Addr != addr || s.token != in.Token || s.Pin != in.Pin
		s.Addr, s.token, s.Pin = addr, in.Token, in.Pin
		if s.Name = strings.TrimSpace(in.Name); s.Name == "" {
			s.Name, _, _ = net.SplitHostPort(addr)
		}
		a.mu.Lock()
		cfg := a.config(s)
		a.mu.Unlock()
		if changed {
			c, err := cfg.DialContext(ctx)
			if err != nil {
				return nil, err
			}
			c.Close()
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if old := a.store.site(s.ID); old != nil {
			*old = *s
			if p := a.pools[s.ID]; p != nil && changed {
				p.Close()
				delete(a.pools, s.ID)
			}
		} else {
			a.store.Sites = append(a.store.Sites, s)
		}
		return map[string]string{"id": s.ID}, a.store.save()
	})
	onSite(a, mux, "site/delete", func(_ context.Context, s *Site, _ onS) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for i, x := range a.store.Sites {
			if x == s {
				a.store.Sites = append(a.store.Sites[:i:i], a.store.Sites[i+1:]...)
				break
			}
		}
		for _, j := range a.jobs {
			if j.site == s && j.cancel != nil {
				j.cancel()
			} else if j.site == s && j.status == jobQueued {
				j.status = jobCancelled
			}
		}
		if p := a.pools[s.ID]; p != nil {
			p.Close()
			delete(a.pools, s.ID)
		}
		return nil, a.store.save()
	})
	type dirs struct {
		onS
		Local string
	}
	onSite(a, mux, "site/dirs", func(_ context.Context, s *Site, in dirs) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		s.LocalDir, a.store.Last = in.Local, s.ID
		return nil, a.store.save()
	})
}

func (a *App) localRoutes(mux *http.ServeMux) {
	type in struct {
		Path  string
		Name  string
		To    string
		Paths []string
	}
	post(a, mux, "local/list", func(_ context.Context, in in) (any, error) {
		if in.Path == "" {
			return listing{Files: []fileView{}, Places: places()}, nil
		}
		p := filepath.Clean(in.Path)
		items, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		hidden := a.store.Settings.ShowHidden
		a.mu.Unlock()
		files := []fileView{}
		for _, d := range items {
			fi, err := d.Info()
			if err == nil && fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				sys := fi
				if fi, err = os.Stat(filepath.Join(p, d.Name())); err == nil && isHidden(sys) && !hidden {
					continue
				}
			}
			if err != nil || !hidden && isHidden(fi) {
				continue
			}
			files = append(files, fileView{d.Name(), fi.IsDir(), fi.Size(), fi.ModTime().Unix(), 0})
		}
		parent := filepath.Dir(p)
		if parent == p {
			parent = ""
		}
		return listing{Path: p, Parent: parent, Files: files}, nil
	})
	post(a, mux, "local/mkdir", func(_ context.Context, in in) (any, error) {
		if err := validName(in.Name); err != nil {
			return nil, err
		}
		if err := os.Mkdir(filepath.Join(in.Path, in.Name), 0o755); errors.Is(err, os.ErrExist) {
			return nil, badRequest{"ce nom existe déjà"}
		} else {
			return nil, err
		}
	})
	post(a, mux, "local/rename", func(_ context.Context, in in) (any, error) {
		if err := validName(in.To); err != nil {
			return nil, err
		}
		from, to := filepath.Join(in.Path, in.Name), filepath.Join(in.Path, in.To)
		if _, err := os.Lstat(to); err == nil && !strings.EqualFold(in.Name, in.To) {
			return nil, badRequest{"ce nom existe déjà"}
		}
		return nil, os.Rename(from, to)
	})
	post(a, mux, "local/delete", func(_ context.Context, in in) (any, error) {
		if len(in.Paths) == 0 {
			return nil, nil
		}
		return nil, recycle(in.Paths)
	})
	post(a, mux, "local/reveal", func(_ context.Context, in in) (any, error) {
		fi, err := os.Stat(in.Path)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			in.Path = filepath.Dir(in.Path)
		}
		return nil, openFolder(in.Path)
	})
}

func (a *App) remoteRoutes(mux *http.ServeMux) {
	type in struct {
		onS
		Path  string
		Name  string
		To    string
		Paths []string
		Mode  uint32
	}
	exists := func(c *client.Session, p string) (bool, error) {
		_, err := c.Stat(p)
		if err == nil || !proto.IsRemote(err) {
			return true, err
		}
		return false, nil
	}
	onSite(a, mux, "remote/list", func(_ context.Context, s *Site, in in) (any, error) {
		if in.Path == "" {
			a.pool(s).Do(false, func(c *client.Session) (err error) { in.Path, err = c.Home(); return })
		}
		p := path.Clean("/" + in.Path)
		var list []proto.Entry
		if err := a.pool(s).Do(true, func(c *client.Session) (err error) { list, err = c.List(p); return }); err != nil {
			return nil, err
		}
		files := []fileView{}
		for _, e := range list {
			if strings.HasSuffix(e.Rel, proto.PartSuffix) {
				continue
			}
			files = append(files, fileView{e.Rel, e.IsDir, int64(e.Size), e.Mtime, e.Mode})
		}
		return listing{Path: p, Parent: path.Dir(p), Files: files}, nil
	})
	onSite(a, mux, "remote/mkdir", func(_ context.Context, s *Site, in in) (any, error) {
		if err := validName(in.Name); err != nil {
			return nil, err
		}
		p := path.Join(in.Path, in.Name)
		return nil, a.pool(s).Do(true, func(c *client.Session) error {
			if found, err := exists(c, p); err != nil {
				return err
			} else if found {
				return badRequest{"ce nom existe déjà"}
			}
			return c.Mkdir(p)
		})
	})
	onSite(a, mux, "remote/rename", func(_ context.Context, s *Site, in in) (any, error) {
		if err := validName(in.To); err != nil {
			return nil, err
		}
		to := path.Join(in.Path, in.To)
		return nil, a.pool(s).Do(false, func(c *client.Session) error {
			if found, err := exists(c, to); err != nil {
				return err
			} else if found {
				return badRequest{"ce nom existe déjà"}
			}
			return c.Rename(path.Join(in.Path, in.Name), to)
		})
	})
	onSite(a, mux, "remote/delete", func(_ context.Context, s *Site, in in) (any, error) {
		for _, p := range in.Paths {
			if err := a.pool(s).Do(false, func(c *client.Session) error { return c.Remove(p, true) }); err != nil {
				return nil, fmt.Errorf("%s : %s", path.Base(p), french(err))
			}
		}
		return nil, nil
	})
	onSite(a, mux, "remote/chmod", func(_ context.Context, s *Site, in in) (any, error) {
		if in.Mode == 0 || in.Mode > 0o777 {
			return nil, badRequest{"permissions non valides"}
		}
		for _, p := range in.Paths {
			err := a.pool(s).Do(true, func(c *client.Session) error {
				e, err := c.Stat(p)
				if err != nil {
					return err
				}
				return c.SetMeta(p, in.Mode, e.Mtime)
			})
			if err != nil {
				return nil, fmt.Errorf("%s : %s", path.Base(p), french(err))
			}
		}
		return nil, nil
	})
	onSite(a, mux, "remote/open", func(ctx context.Context, s *Site, in in) (any, error) {
		return nil, a.openRemote(ctx, s, in.Path)
	})
	post(a, mux, "edit/close", func(_ context.Context, in struct{ ID int }) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for i, e := range a.edits {
			if e.ID == in.ID {
				e.stop()
				a.edits = append(a.edits[:i:i], a.edits[i+1:]...)
				break
			}
		}
		return nil, nil
	})
	mux.HandleFunc("POST /api/run", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Site, Dir, Cmd string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		s, err := a.site(in.Site)
		code := 0
		if err == nil {
			a.mu.Lock()
			cfg := a.config(s)
			a.mu.Unlock()
			code, err = cfg.Run(r.Context(), in.Dir, in.Cmd, flushWriter{w})
		}
		if err != nil {
			fmt.Fprintf(w, "\x00!%s", french(err))
		} else {
			fmt.Fprintf(w, "\x00%d", code)
		}
	})
}

type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	f.w.(http.Flusher).Flush()
	return n, err
}

func title(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	if len(names) == 2 {
		return names[0] + " et " + names[1]
	}
	return fmt.Sprintf("%s et %d autres", names[0], len(names)-1)
}

func (a *App) jobRoutes(mux *http.ServeMux) {
	type in struct {
		onS
		Paths []string
		To    string
		Skip  bool
	}
	siteCfg := func(s *Site) *client.Config { a.mu.Lock(); defer a.mu.Unlock(); return a.config(s) }

	onSite(a, mux, "upload", func(_ context.Context, s *Site, in in) (any, error) {
		var items []client.Item
		var names []string
		for _, p := range in.Paths {
			n := filepath.Base(p)
			names = append(names, n)
			items = append(items, client.Item{Local: p, Remote: path.Join(in.To, n)})
		}
		if len(items) == 0 {
			return nil, badRequest{"rien à envoyer"}
		}
		a.addJob(&job{kind: "upload", site: s, title: title(names), dest: in.To, prog: &client.Progress{},
			run: func(ctx context.Context, j *job) error {
				return siteCfg(s).Upload(ctx, items, client.Options{SkipExisting: in.Skip, Compress: a.compress(), Progress: j.prog})
			}})
		return nil, nil
	})
	onSite(a, mux, "download", func(_ context.Context, s *Site, in in) (any, error) {
		var items []client.Item
		var names []string
		for _, p := range in.Paths {
			n := path.Base(p)
			local, err := client.SafeJoin(in.To, n)
			if err != nil {
				return nil, fmt.Errorf("%s : %s", n, french(err))
			}
			names = append(names, n)
			items = append(items, client.Item{Local: local, Remote: p})
		}
		if len(items) == 0 {
			return nil, badRequest{"rien à télécharger"}
		}
		a.addJob(&job{kind: "download", site: s, title: title(names), dest: in.To, prog: &client.Progress{},
			run: func(ctx context.Context, j *job) error {
				return siteCfg(s).Download(ctx, items, client.Options{SkipExisting: in.Skip, Compress: a.compress(), Progress: j.prog})
			}})
		return nil, nil
	})
	type deploy struct {
		onS
		Local, Remote, Cmd, Skip string
		Delete                   bool
	}
	options := func(in deploy) (client.Options, error) {
		o := client.Options{Compress: a.compress(), Delete: in.Delete}
		for _, p := range strings.FieldsFunc(in.Skip, func(r rune) bool { return r == ',' || r == '\n' }) {
			if p = strings.TrimSpace(p); p != "" {
				o.Exclude = append(o.Exclude, p)
			}
		}
		if err := client.CheckPatterns(o.Exclude); err != nil {
			return o, badRequest{"une exclusion n'est pas valide"}
		}
		if fi, err := os.Stat(in.Local); err != nil || !fi.IsDir() {
			return o, badRequest{"le dossier local est introuvable"}
		}
		return o, nil
	}
	onSite(a, mux, "deploy/preview", func(ctx context.Context, s *Site, in deploy) (any, error) {
		o, err := options(in)
		if err != nil {
			return nil, err
		}
		gone := []string{}
		o.DryRun, o.Progress = true, &client.Progress{}
		o.Log = func(l string) {
			if p, ok := strings.CutPrefix(l, "delete "); ok && len(gone) < 200 {
				gone = append(gone, p)
			}
		}
		err = siteCfg(s).Upload(ctx, []client.Item{{Local: in.Local, Remote: path.Clean("/" + in.Remote)}}, o)
		return map[string]any{"gone": gone, "count": o.Progress.Deleted.Load(), "send": o.Progress.TotalFiles.Load()}, err
	})
	onSite(a, mux, "deploy", func(_ context.Context, s *Site, in deploy) (any, error) {
		opt, err := options(in)
		if err != nil {
			return nil, err
		}
		in.Remote = path.Clean("/" + in.Remote)
		a.mu.Lock()
		s.DeployLocal, s.DeployRemote, s.DeployCmd, s.DeploySkip, s.DeployDelete = in.Local, in.Remote, in.Cmd, in.Skip, in.Delete
		err = a.store.save()
		a.mu.Unlock()
		if err != nil {
			return nil, err
		}
		a.addJob(&job{kind: "deploy", site: s, title: filepath.Base(in.Local), dest: in.Remote, prog: &client.Progress{},
			run: func(ctx context.Context, j *job) error {
				cfg := siteCfg(s)
				o := opt
				o.Progress = j.prog
				err := cfg.Upload(ctx, []client.Item{{Local: in.Local, Remote: in.Remote}}, o)
				if err != nil || strings.TrimSpace(in.Cmd) == "" {
					return err
				}
				code, err := cfg.Run(ctx, in.Remote, in.Cmd, &j.output)
				if err == nil && code != 0 {
					err = fmt.Errorf("fichiers envoyés, mais la commande a échoué (code %d)", code)
				}
				return err
			}})
		return nil, nil
	})
	post(a, mux, "job/cancel", func(_ context.Context, in struct{ ID int }) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if j := a.job(in.ID); j != nil {
			if j.status == jobQueued {
				j.status = jobCancelled
			} else if j.status == jobRunning {
				j.cancel()
			}
		}
		return nil, nil
	})
	post(a, mux, "job/retry", func(_ context.Context, in struct{ ID int }) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if j := a.job(in.ID); j != nil && j.run != nil && (j.status == jobFailed || j.status == jobCancelled) {
			j.status = jobQueued
			a.pump()
		}
		return nil, nil
	})
	post(a, mux, "job/clear", func(_ context.Context, _ struct{}) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		var keep []*job
		for _, j := range a.jobs {
			if j.status == jobQueued || j.status == jobRunning {
				keep = append(keep, j)
			}
		}
		a.jobs = keep
		return nil, nil
	})

	type drop struct {
		onS
		To, Title   string
		Dirs        []string
		Files, Size int64
	}
	onSite(a, mux, "drop/begin", func(_ context.Context, s *Site, in drop) (any, error) {
		for _, d := range in.Dirs {
			if err := a.pool(s).Do(true, func(c *client.Session) error { return c.Mkdir(path.Join(in.To, d)) }); err != nil {
				return nil, err
			}
		}
		j := &job{kind: "upload", site: s, title: in.Title, dest: in.To, prog: &client.Progress{}}
		a.addJob(j)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.begin(j)
		j.pool = client.NewPool(a.config(s), a.store.Settings.Conns)
		j.prog.TotalBytes.Store(in.Size)
		j.prog.TotalFiles.Store(in.Files)
		return map[string]int{"id": j.id}, nil
	})
	running := func(id int) *job {
		a.mu.Lock()
		defer a.mu.Unlock()
		if j := a.job(id); j != nil && j.pool != nil && j.status == jobRunning {
			return j
		}
		return nil
	}
	mux.HandleFunc("PUT /api/drop/file", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		id, _ := strconv.Atoi(q.Get("job"))
		mtime, _ := strconv.ParseInt(q.Get("mtime"), 10, 64)
		j := running(id)
		if j == nil {
			reply(w, nil, context.Canceled)
			return
		}
		want := r.ContentLength
		var got int64
		body := readerFunc(func(p []byte) (int, error) {
			n, err := r.Body.Read(p)
			got += int64(n)
			if err == io.EOF && want >= 0 && got != want {
				err = io.ErrClosedPipe
			}
			return n, err
		})
		err := j.pool.UploadStream(j.ctx, body, path.Join(j.dest, path.Clean("/"+q.Get("path"))), mtime,
			func(n int) { j.prog.Bytes.Add(int64(n)) })
		j.prog.Files.Add(1)
		reply(w, nil, err)
	})
	post(a, mux, "drop/end", func(_ context.Context, in struct {
		ID     int
		Failed []string
	}) (any, error) {
		if j := running(in.ID); j != nil {
			a.mu.Lock()
			defer a.mu.Unlock()
			var err error
			if len(in.Failed) > 0 {
				err = fmt.Errorf("%d fichier(s) en échec, le reste est transféré", len(in.Failed))
			}
			if j.ctx.Err() != nil {
				err = context.Canceled
			}
			a.finish(j, err)
			sort.Strings(in.Failed)
			j.files = in.Failed
			j.pool.Close()
		}
		return nil, nil
	})
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
