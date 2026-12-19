package kit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
)

type Persister interface {
	Read(key string) ([]byte, bool, error)
	Write(key string, value []byte) error
}

type HostState struct{}

func (HostState) Read(key string) ([]byte, bool, error) {
	h := sdkruntime.Host()
	if h == nil {
		return nil, false, errors.New("Silo's plugin storage is not connected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.ReadInstanceState(ctx, key)
}

func (HostState) Write(key string, value []byte) error {
	h := sdkruntime.Host()
	if h == nil {
		return errors.New("Silo's plugin storage is not connected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.WriteInstanceState(ctx, key, value)
}

const settingsKey = "settings"

type Store[T any] struct {
	mu     sync.Mutex
	loaded bool
	v      T
	P      Persister
}

func (s *Store[T]) loadLocked() {
	if s.loaded || s.P == nil {
		return
	}
	b, ok, err := s.P.Read(settingsKey)
	if err != nil {
		return
	}
	s.loaded = true
	if ok {
		_ = json.Unmarshal(b, &s.v)
	}
}

func (s *Store[T]) Get() T {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	return s.v
}

func (s *Store[T]) Update(f func(old T) T) (T, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	next := f(s.v)
	b, err := json.Marshal(next)
	if err != nil {
		return s.v, err
	}
	if s.P == nil {
		return s.v, errors.New("Silo's plugin storage is not available")
	}
	if err := s.P.Write(settingsKey, b); err != nil {
		return s.v, err
	}
	s.v = next
	s.loaded = true
	return next, nil
}

type Conn struct {
	SiloURL   string `json:"silo_url"`
	SiloKey   string `json:"silo_admin_key"`
	PlexURL   string `json:"plex_url"`
	PlexToken string `json:"plex_token"`
}

type ConnView struct {
	SiloURL      string   `json:"silo_url"`
	HasSiloKey   bool     `json:"has_silo_admin_key"`
	PlexURL      string   `json:"plex_url"`
	HasPlexToken bool     `json:"has_plex_token"`
	Missing      []string `json:"missing"`
}

func (c Conn) Merge(old Conn) Conn {
	if strings.TrimSpace(c.SiloKey) == "" {
		c.SiloKey = old.SiloKey
	}
	if strings.TrimSpace(c.PlexToken) == "" {
		c.PlexToken = old.PlexToken
	}
	c.SiloURL = strings.TrimRight(strings.TrimSpace(c.SiloURL), "/")
	c.PlexURL = strings.TrimRight(strings.TrimSpace(c.PlexURL), "/")
	c.SiloKey = strings.TrimSpace(c.SiloKey)
	c.PlexToken = strings.TrimSpace(c.PlexToken)
	return c
}

func (c Conn) View() ConnView {
	return ConnView{SiloURL: c.SiloURL, HasSiloKey: c.SiloKey != "", PlexURL: c.PlexURL, HasPlexToken: c.PlexToken != "", Missing: c.Missing()}
}

func (c Conn) Missing() []string {
	var out []string
	if c.SiloURL == "" {
		out = append(out, "Silo address")
	}
	if c.SiloKey == "" {
		out = append(out, "Silo admin API key")
	}
	if c.PlexURL == "" {
		out = append(out, "Plex address")
	}
	if c.PlexToken == "" {
		out = append(out, "Plex owner token")
	}
	return out
}

func Lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func ParseNames(s string) map[string]string {
	out := map[string]string{}
	for _, l := range Lines(s) {
		from, to, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
			continue
		}
		out[strings.ToLower(strings.TrimSpace(from))] = strings.TrimSpace(to)
	}
	return out
}
