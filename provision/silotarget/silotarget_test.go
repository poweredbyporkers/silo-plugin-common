package silotarget

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

type call struct {
	method string
	path   string
	body   map[string]any
	auth   string
}

func newFake(t *testing.T, libs string) (*httptest.Server, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		calls = append(calls, call{r.Method, r.URL.Path, body, r.Header.Get("Authorization")})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/libraries":
			_, _ = w.Write([]byte(libs))
		case r.URL.Path == "/api/v2/libraries/t1/providers":
			_, _ = w.Write([]byte(`{"levels":[{"content_level":"movie","entries":[{"capability_id":"c","plugin_installation_id":"p","priority":1,"enabled":true,"provider_slug":"x","local":false}]}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/libraries":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"new1","name":"x"}`))
		case r.URL.Path == "/api/v2/libraries/new1/check-mount":
			_, _ = w.Write([]byte(`{"healthy":false,"status":"missing"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			if r.URL.Query().Get("cursor") == "" {
				_, _ = w.Write([]byte(`{"items":[{"id":"u1","username":"Alice"}],"page":{"has_more":true,"next_cursor":"c2"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"u2","username":"bob"}],"page":{"has_more":false}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/users":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"u9"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/u9/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p1"}]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/admin/users/u9/profiles/p1":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

const libsBody = `{"items":[
{"id":"t1","name":"template-movie","type":"movies","paths":["/empty"],"metadata_language":"en","box_sets_enabled":true,"trailer_kinds":[],"poster_url":"x","sort_order":1,"enabled":true},
{"id":"l2","name":"Existing","type":"movies","paths":["/a"]}]}`

func TestExistingPagesUsersAndLowercasesNames(t *testing.T) {
	srv, _ := newFake(t, libsBody)
	have, err := New(srv.URL, "k", WithRequestGap(0)).Existing(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if have.Users["alice"] != "u1" || have.Users["bob"] != "u2" || have.Libraries["existing"] != "l2" {
		t.Errorf("have = %+v", have)
	}
}

func TestTemplateCopiesOnlyCreatableSettingsAndProviders(t *testing.T) {
	srv, _ := newFake(t, libsBody)
	c := New(srv.URL, "k", WithRequestGap(0))
	s, err := c.Template(context.Background(), provision.Movie)
	if err != nil {
		t.Fatal(err)
	}
	if s["metadata_language"] != "en" || s["box_sets_enabled"] != true {
		t.Errorf("settings = %v", s)
	}
	for _, bad := range []string{"id", "name", "paths", "poster_url", "sort_order", "enabled", "type"} {
		if _, ok := s[bad]; ok {
			t.Errorf("settings must not carry %q", bad)
		}
	}
	prov, _ := json.Marshal(s["providers"])
	if strings.Contains(string(prov), "provider_slug") || !strings.Contains(string(prov), "plugin_installation_id") {
		t.Errorf("providers = %s", prov)
	}
	if _, err := c.Template(context.Background(), provision.TV); !errors.Is(err, provision.ErrNoTemplate) {
		t.Errorf("got %v, want ErrNoTemplate", err)
	}
}

func TestCreateLibraryMergesTemplateAndMapsType(t *testing.T) {
	srv, calls := newFake(t, libsBody)
	id, err := New(srv.URL, "key1", WithRequestGap(0)).CreateLibrary(context.Background(),
		provision.Library{Name: "TV", Type: provision.TV, Paths: []string{"/tv"}}, provision.Settings{"metadata_language": "en"})
	if err != nil || id != "new1" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	c := (*calls)[0]
	if c.body["type"] != "series" || c.body["name"] != "TV" || c.body["metadata_language"] != "en" || c.auth != "Bearer key1" {
		t.Errorf("call = %+v", c)
	}
}

func TestCreateUserForcesPasswordChangeAndMarksKids(t *testing.T) {
	srv, calls := newFake(t, libsBody)
	err := New(srv.URL, "k", WithRequestGap(0)).CreateUser(context.Background(),
		provision.User{Name: "Kid", Email: "k@amelia.invalid", Kids: true}, "pw123", []string{"l2"})
	if err != nil {
		t.Fatal(err)
	}
	c := (*calls)[0]
	if c.body["require_password_change"] != true || c.body["role"] != "user" || c.body["password"] != "pw123" {
		t.Errorf("create body = %v", c.body)
	}
	last := (*calls)[len(*calls)-1]
	if last.method != http.MethodPatch || last.body["is_child"] != true {
		t.Errorf("last call = %+v", last)
	}
}

func TestCheckLibraryReportsUnhealthyMounts(t *testing.T) {
	srv, _ := newFake(t, libsBody)
	err := New(srv.URL, "k", WithRequestGap(0)).CheckLibrary(context.Background(), "new1")
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("got %v", err)
	}
}

func TestCallWaitsOutRateLimitsAndRetries(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if hits.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if !strings.Contains(string(b), `"name":"Movies"`) {
			t.Errorf("retried request lost its body: %q", b)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"new1"}`))
	}))
	t.Cleanup(srv.Close)
	id, err := New(srv.URL, "k", WithRequestGap(0)).CreateLibrary(context.Background(),
		provision.Library{Name: "Movies", Type: provision.Movie, Paths: []string{"/m"}}, nil)
	if err != nil || id != "new1" || hits.Load() != 3 {
		t.Errorf("id=%q err=%v hits=%d", id, err, hits.Load())
	}
}
