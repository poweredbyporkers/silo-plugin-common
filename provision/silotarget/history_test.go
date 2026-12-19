package silotarget

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

func TestHistoryMappingsPageAndCreateAndRun(t *testing.T) {
	var created map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/admin/history-imports/mappings" && r.Method == http.MethodGet:
			if r.URL.Query().Get("source_id") != "s1" {
				t.Errorf("source_id=%q", r.URL.Query().Get("source_id"))
			}
			if r.URL.Query().Get("cursor") == "" {
				_, _ = w.Write([]byte(`{"items":[{"id":"m1","external_user_id":"11","silo_profile_id":"p1"}],"page":{"has_more":true,"next_cursor":"c2"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"m2","external_user_id":"22","silo_profile_id":"p2"}],"page":{"has_more":false}}`))
		case r.URL.Path == "/api/v2/admin/history-imports/mappings" && r.Method == http.MethodPost:
			_ = json.NewDecoder(r.Body).Decode(&created)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"m3"}`))
		case r.URL.Path == "/api/v2/admin/history-imports/mappings/m3/run":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"r1","status":"queued","terminal":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "key", WithRequestGap(0))
	ctx := context.Background()
	ms, err := c.HistoryMappings(ctx, "s1")
	if err != nil || len(ms) != 2 || ms[1].ID != "m2" {
		t.Fatalf("mappings=%v err=%v", ms, err)
	}
	m, err := c.CreateHistoryMapping(ctx, "s1", provision.ExternalUser{ID: "33", Name: "x"}, "7", "p7")
	if err != nil || m.ID != "m3" {
		t.Fatalf("create=%v %v", m, err)
	}
	if created["silo_user_id"] != "7" || created["silo_profile_id"] != "p7" || created["external_user_id"] != "33" || created["source_id"] != "s1" {
		t.Fatalf("body=%v", created)
	}
	run, err := c.RunHistoryMapping(ctx, "m3")
	if err != nil || run.ID != "r1" || run.Terminal {
		t.Fatalf("run=%v %v", run, err)
	}
}

func TestProfilesDoesNotSendPagingToTheProfileEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"7","username":"ali","email":"s@example.com"}],"page":{"has_more":false}}`))
		case "/api/v2/admin/users/7/profiles":
			if len(r.URL.Query()) != 0 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"detail":"unknown query parameter"}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"p7","name":"Alice","is_primary":true}],"page":{"has_more":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	got, err := New(srv.URL, "k", WithRequestGap(0)).Profiles(context.Background())
	if err != nil || len(got) != 1 || got[0].ProfileID != "p7" || !got[0].Primary || got[0].Email != "s@example.com" {
		t.Fatalf("profiles=%+v err=%v", got, err)
	}
}
