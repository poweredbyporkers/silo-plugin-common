package steps

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
	"github.com/poweredbyporkers/silo-plugin-common/provision/silotarget"
)

func fakeSilo(t *testing.T, sources string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/admin/history-imports/capabilities":
			_, _ = w.Write([]byte(`{"state":"available"}`))
		case "/api/v2/admin/history-import-sources":
			_, _ = w.Write([]byte(sources))
		case "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"7","username":"ali"}],"page":{"has_more":false}}`))
		case "/api/v2/admin/users/7/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p7","name":"Alice"}],"page":{"has_more":false}}`))
		case "/api/v2/admin/history-imports/sources/s1/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"22","name":"plexuser4"}],"page":{"has_more":false}}`))
		case "/api/v2/admin/history-imports/mappings":
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHistoryPlansSourceCreationWhenMissing(t *testing.T) {
	srv := fakeSilo(t, `{"items":[],"page":{"has_more":false}}`)
	var out bytes.Buffer
	err := History(context.Background(), HistoryOptions{
		Pairs:     []provision.HistoryPair{{Name: "alice", PlexAccount: "plexuser4", SiloAccount: "p7"}},
		SourceURL: "http://plex:32400",
	}, silotarget.New(srv.URL, "k", silotarget.WithRequestGap(0)), &out)
	if err != nil || !strings.Contains(out.String(), "would create") {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

func TestHistoryPlansMappingForExistingSource(t *testing.T) {
	srv := fakeSilo(t, `{"items":[{"id":"s1","name":"Plex (Amelia)","source_type":"plex","base_url":"http://plex:32400","enabled":true,"has_admin_token":true}],"page":{"has_more":false}}`)
	var out bytes.Buffer
	err := History(context.Background(), HistoryOptions{
		Pairs:     []provision.HistoryPair{{Name: "alice", PlexAccount: "plexuser4", SiloAccount: "p7"}},
		SourceURL: "http://plex:32400",
		All:       true,
	}, silotarget.New(srv.URL, "k", silotarget.WithRequestGap(0)), &out)
	if err != nil || !strings.Contains(out.String(), "needs mapping") || !strings.Contains(out.String(), "[import]") || !strings.Contains(out.String(), "plan only") {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

func TestHistoryRefusesWithoutPairs(t *testing.T) {
	if err := History(context.Background(), HistoryOptions{}, silotarget.New("http://x", "k"), &bytes.Buffer{}); err == nil {
		t.Fatal("want error with no pairs")
	}
}

func TestHistoryPersonalImportUsesOwnTokenAndProfile(t *testing.T) {
	var body map[string]any
	var startProfile, pollProfile, startAuth, keyUser string
	deleted := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/admin/api-keys" && r.Method == http.MethodPost:
			var kb map[string]any
			_ = json.NewDecoder(r.Body).Decode(&kb)
			keyUser, _ = kb["user_id"].(string)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"k5","user_id":"7","label":"x","key":"sa_user7"}`))
		case r.URL.Path == "/api/v2/admin/api-keys/k5" && r.Method == http.MethodDelete:
			deleted = r.Header.Get("Authorization") == "Bearer k"
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v2/admin/history-imports/capabilities":
			_, _ = w.Write([]byte(`{"state":"available"}`))
		case r.URL.Path == "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"7","username":"ali"}],"page":{"has_more":false}}`))
		case r.URL.Path == "/api/v2/admin/users/7/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p7","name":"Alice"}],"page":{"has_more":false}}`))
		case r.URL.Path == "/api/v2/history-imports/runs" && r.Method == http.MethodPost:
			startProfile = r.Header.Get("X-Profile-Id")
			startAuth = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"r9","status":"queued","terminal":false}`))
		case r.URL.Path == "/api/v2/history-imports/runs/r9":
			pollProfile = r.Header.Get("X-Profile-Id")
			_, _ = w.Write([]byte(`{"id":"r9","status":"completed","terminal":true,"history_created":1240,"progress_updated":115}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	var out bytes.Buffer
	err := History(context.Background(), HistoryOptions{
		Pairs:     []provision.HistoryPair{{Name: "alice", PlexAccount: "plexuser4", SiloAccount: "Alice", PlexToken: "her-token"}},
		SourceURL: "http://plex:32400",
		All:       true,
		Yes:       true,
	}, silotarget.New(srv.URL, "k", silotarget.WithRequestGap(0)), &out)
	if err != nil {
		t.Fatalf("err=%v out=%s", err, out.String())
	}
	if body["plex_token"] != "her-token" || body["plex_base_url"] != "http://plex:32400" || body["profile_id"] != "p7" || body["source"] != "plex" {
		t.Fatalf("body=%v", body)
	}
	if keyUser != "7" || startAuth != "Bearer sa_user7" || !deleted {
		t.Fatalf("import must run on a temporary key for the user and delete it with the admin key: user=%q auth=%q deleted=%v", keyUser, startAuth, deleted)
	}
	if startProfile != "p7" || pollProfile != "p7" {
		t.Fatalf("profile headers start=%q poll=%q", startProfile, pollProfile)
	}
	if !strings.Contains(out.String(), "progress 115") || strings.Contains(out.String(), "her-token") {
		t.Fatalf("out=%s", out.String())
	}
}
