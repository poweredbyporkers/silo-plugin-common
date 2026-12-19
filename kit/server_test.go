package kit

import (
	"context"
	"net/http"
	"testing"
	"testing/fstest"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

type nopApp struct{}

func (nopApp) Conn() Conn                       { return Conn{} }
func (nopApp) Settings() any                    { return map[string]string{} }
func (nopApp) SaveSettings([]byte) (any, error) { return map[string]string{}, nil }
func (nopApp) Task(string, bool) (Task, error)  { return nil, context.Canceled }
func (nopApp) Route(context.Context, *pluginv1.HandleHTTPRequest) (*pluginv1.HandleHTTPResponse, bool, error) {
	return nil, false, nil
}

func Request(method, path, role, body string) *pluginv1.HandleHTTPRequest {
	h := map[string]string{}
	if role != "" {
		h["X-Silo-User-Id"] = "1"
		h["X-Silo-User-Role"] = role
	}
	return &pluginv1.HandleHTTPRequest{Method: method, Path: path, Headers: h, Body: []byte(body)}
}

func TestEveryKitRouteRefusesNonAdminsAndAnonymous(t *testing.T) {
	s := &Server{App: nopApp{}, Jobs: NewRunner(), UI: fstest.MapFS{"ui/index.html": {Data: []byte("x")}, "ui/app.js": {Data: []byte("x")}}}
	for _, role := range []string{"", "user"} {
		for _, r := range [][2]string{{"GET", "/ui"}, {"GET", "/app.js"}, {"GET", "/kit.js"}, {"GET", "/app.css"}, {"GET", "/api/state"}, {"GET", "/api/settings"}, {"POST", "/api/settings"}, {"POST", "/api/start"}, {"GET", "/api/job"}, {"POST", "/api/cancel"}} {
			resp, err := s.Handle(context.Background(), Request(r[0], r[1], role, "{}"))
			if err != nil || resp.GetStatusCode() != http.StatusForbidden {
				t.Fatalf("%s %s as %q: status=%d err=%v", r[0], r[1], role, resp.GetStatusCode(), err)
			}
		}
	}
	for _, p := range []string{"/ui", "/app.js", "/kit.js", "/app.css"} {
		resp, _ := s.Handle(context.Background(), Request("GET", p, "admin", ""))
		if resp.GetStatusCode() != 200 {
			t.Fatalf("%s: %d", p, resp.GetStatusCode())
		}
	}
}
