//go:build windows

package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"blitz/internal/client"
)

type Site struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Addr   string `json:"addr"`
	Pin    string `json:"pin"`
	Secret string `json:"secret"`

	LocalDir     string `json:"localDir"`
	DeployLocal  string `json:"deployLocal"`
	DeployRemote string `json:"deployRemote"`
	DeployCmd    string `json:"deployCmd"`
	DeploySkip   string `json:"deploySkip"`
	DeployDelete bool   `json:"deployDelete"`

	token string
}

type Settings struct {
	Conns      int    `json:"conns"`
	Jobs       int    `json:"jobs"`
	Theme      string `json:"theme"`
	Editor     string `json:"editor"`
	ShowHidden bool   `json:"showHidden"`
	Compress   string `json:"compress"`
	NoUpdates  bool   `json:"noUpdates"`
	Dock       int    `json:"dock"`
}

func (s *Settings) fix() {
	if s.Conns < 1 || s.Conns > 32 {
		s.Conns = 8
	}
	if s.Jobs < 1 || s.Jobs > 6 {
		s.Jobs = 2
	}
	if s.Dock < 120 || s.Dock > 1200 {
		s.Dock = 210
	}
	if s.Compress != "always" && s.Compress != "never" {
		s.Compress = "auto"
	}
	if s.Theme != "light" && s.Theme != "dark" {
		s.Theme = "auto"
	}
}

type store struct {
	path     string
	Sites    []*Site  `json:"sites"`
	Settings Settings `json:"settings"`
	Last     string   `json:"last"`
}

func openStore(path string) (*store, error) {
	st := &store{path: path}
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, st); err != nil {
			os.Rename(path, path+".broken")
			st = &store{path: path}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	st.Settings.fix()
	for _, s := range st.Sites {
		if raw, err := base64.StdEncoding.DecodeString(s.Secret); err == nil {
			if b, err := unprotect(raw); err == nil {
				s.token = string(b)
			}
		}
	}
	return st, nil
}

func (st *store) save() error {
	for _, s := range st.Sites {
		if s.token == "" {
			continue
		}
		b, err := protect([]byte(s.token))
		if err != nil {
			return err
		}
		s.Secret = base64.StdEncoding.EncodeToString(b)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

func (st *store) site(id string) *Site {
	for _, s := range st.Sites {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func parseLink(link string) (addr, token, pin string, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "blitz" || u.User == nil || u.User.Username() == "" || u.Host == "" {
		return "", "", "", fmt.Errorf("ce lien n'est pas valide : il doit commencer par blitz:// et contenir le jeton")
	}
	addr, err = client.NormalizeAddr(u.Host)
	return addr, u.User.Username(), u.Query().Get("fp"), err
}
