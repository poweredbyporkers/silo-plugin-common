package kit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type memState map[string][]byte

func (m memState) Read(k string) ([]byte, bool, error) { b, ok := m[k]; return b, ok, nil }
func (m memState) Write(k string, b []byte) error      { m[k] = append([]byte(nil), b...); return nil }

func TestShardedMapRoundTripsAndOnlyWritesChangedShards(t *testing.T) {
	st := memState{}
	m := &ShardedMap{P: st, Prefix: "art"}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	m.Set("c1:poster", "/p/1")
	if err := m.Flush(); err != nil || len(st) != 1 {
		t.Fatalf("flush wrote %d shards err=%v", len(st), err)
	}
	again := &ShardedMap{P: st, Prefix: "art"}
	_ = again.Load()
	if again.Get("c1:poster") != "/p/1" {
		t.Fatal("value lost across reload")
	}
	for k := range st {
		if !strings.HasPrefix(k, "art-") {
			t.Fatalf("unexpected key %q", k)
		}
	}
}

func TestStoreKeepsSecretsWhenBlankAndSurvivesReload(t *testing.T) {
	st := memState{}
	s := &Store[Conn]{P: st}
	if _, err := s.Update(func(old Conn) Conn {
		return Conn{SiloURL: "http://s/", SiloKey: "k1", PlexURL: "http://p", PlexToken: "t1"}.Merge(old)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(func(old Conn) Conn { return Conn{SiloURL: "http://s2", PlexURL: "http://p"}.Merge(old) }); err != nil {
		t.Fatal(err)
	}
	got := (&Store[Conn]{P: st}).Get()
	if got.SiloKey != "k1" || got.PlexToken != "t1" || got.SiloURL != "http://s2" {
		t.Fatalf("got %+v", got)
	}
	if v := got.View(); len(v.Missing) != 0 || !v.HasSiloKey {
		t.Fatalf("view %+v", v)
	}
}

func TestSuggestSiloPicksTheFirstAddressThatAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	got := SuggestSilo(context.Background(), []string{"", "http://127.0.0.1:1", "not a url", srv.URL + "/api/v2/plugin-content/plugins/5/ui"})
	if got != srv.URL {
		t.Fatalf("got %q want %q", got, srv.URL)
	}
	m := withSuggestion(context.Background(), map[string]string{"silo_url": "http://set"}, []string{srv.URL}).(map[string]any)
	if _, ok := m["suggested_silo_url"]; ok {
		t.Fatal("a saved address must not be replaced by a suggestion")
	}
}

func TestCheckNamesTheRejectedKeyAndToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer good" || r.Header.Get("X-Plex-Token") == "good" {
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	if p := (Conn{SiloURL: srv.URL, SiloKey: "good", PlexURL: srv.URL, PlexToken: "good"}).Check(context.Background()); len(p) != 0 {
		t.Fatalf("good details reported %v", p)
	}
	p := (Conn{SiloURL: srv.URL, SiloKey: "bad", PlexURL: srv.URL, PlexToken: "bad"}).Check(context.Background())
	if len(p) != 2 || !strings.Contains(p[0], "rejected the admin API key") || !strings.Contains(p[1], "rejected the token") {
		t.Fatalf("problems=%v", p)
	}
}
