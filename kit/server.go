package kit

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	goruntime "runtime"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/httproute"
	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtimedefault"
)

//go:embed ui/kit.js ui/app.css
var kitFS embed.FS

type App interface {
	Conn() Conn
	Settings() any
	SaveSettings(body []byte) (any, error)
	Task(step string, apply bool) (Task, error)
	Route(ctx context.Context, req *pluginv1.HandleHTTPRequest) (*pluginv1.HandleHTTPResponse, bool, error)
}

type Server struct {
	pluginv1.UnimplementedHttpRoutesServer
	App  App
	Jobs *Runner
	UI   fs.FS
}

func respond(status int, contentType string, body []byte) *pluginv1.HandleHTTPResponse {
	return &pluginv1.HandleHTTPResponse{
		StatusCode: int32(status),
		Headers:    map[string]string{"Content-Type": contentType, "Cache-Control": "no-store"},
		Body:       body,
	}
}

func JSON(status int, v any) (*pluginv1.HandleHTTPResponse, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return respond(status, "application/json", b), nil
}

func Fail(status int, msg string) (*pluginv1.HandleHTTPResponse, error) {
	return JSON(status, map[string]string{"error": msg})
}

func asset(files fs.FS, name, contentType string) (*pluginv1.HandleHTTPResponse, error) {
	b, err := fs.ReadFile(files, name)
	if err != nil {
		return nil, err
	}
	return respond(http.StatusOK, contentType, b), nil
}

func (s *Server) Handle(ctx context.Context, req *pluginv1.HandleHTTPRequest) (*pluginv1.HandleHTTPResponse, error) {
	viewer, ok := httproute.ViewerOf(req)
	if !ok || !viewer.Admin {
		return Fail(http.StatusForbidden, "administrators only")
	}
	get, post := req.GetMethod() == http.MethodGet, req.GetMethod() == http.MethodPost
	switch path := req.GetPath(); {
	case get && path == "/ui":
		return asset(s.UI, "ui/index.html", "text/html; charset=utf-8")
	case get && path == "/app.js":
		return asset(s.UI, "ui/app.js", "text/javascript; charset=utf-8")
	case get && path == "/kit.js":
		return asset(kitFS, "ui/kit.js", "text/javascript; charset=utf-8")
	case get && path == "/app.css":
		return asset(kitFS, "ui/app.css", "text/css; charset=utf-8")
	case get && path == "/api/state":
		out := map[string]any{"recent": s.Jobs.Recent()}
		if j := s.Jobs.Latest(); j != nil {
			out["latest"] = j.View()
		}
		if st, ok := s.App.(Statuser); ok {
			out["auto"] = st.Status()
		}
		return JSON(http.StatusOK, out)
	case get && path == "/api/settings":
		origin, _ := req.GetQuery().AsMap()["origin"].(string)
		return JSON(http.StatusOK, withSuggestion(ctx, s.App.Settings(), s.Candidates(origin)))
	case post && path == "/api/settings":
		if j := s.Jobs.Latest(); j != nil && j.Running() {
			return Fail(http.StatusConflict, "a run is in progress; wait for it to finish")
		}
		v, err := s.App.SaveSettings(req.GetBody())
		if err != nil {
			return Fail(http.StatusBadRequest, "could not save: "+err.Error())
		}
		return JSON(http.StatusOK, withProblems(v, s.App.Conn().Check(ctx)))
	case post && path == "/api/start":
		return s.start(req)
	case get && path == "/api/job":
		id, _ := req.GetQuery().AsMap()["id"].(string)
		j, ok := s.Jobs.Get(id)
		if !ok {
			return Fail(http.StatusNotFound, "no such job")
		}
		return JSON(http.StatusOK, j.View())
	case post && path == "/api/cancel":
		var body struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.GetBody(), &body)
		if !s.Jobs.Stop(body.ID) {
			return Fail(http.StatusNotFound, "no such job")
		}
		return JSON(http.StatusOK, map[string]bool{"cancelling": true})
	}
	if resp, ok, err := s.App.Route(ctx, req); ok || err != nil {
		return resp, err
	}
	return Fail(http.StatusNotFound, "no such route")
}

func (s *Server) start(req *pluginv1.HandleHTTPRequest) (*pluginv1.HandleHTTPResponse, error) {
	var body struct {
		Step  string `json:"step"`
		Apply bool   `json:"apply"`
	}
	if err := json.Unmarshal(req.GetBody(), &body); err != nil {
		return Fail(http.StatusBadRequest, "invalid request body")
	}
	t, err := s.App.Task(body.Step, body.Apply)
	if err != nil {
		return Fail(http.StatusBadRequest, err.Error())
	}
	j, err := s.Jobs.Start(body.Step, body.Apply, t)
	if errors.Is(err, ErrBusy) {
		return Fail(http.StatusConflict, err.Error())
	}
	if err != nil {
		return Fail(http.StatusInternalServerError, err.Error())
	}
	return JSON(http.StatusAccepted, map[string]string{"id": j.ID})
}

type Statuser interface {
	Status() any
}

type RunnerUser interface {
	UseRunner(r *Runner)
}

type Scheduler interface {
	RunScheduled(ctx context.Context, key string) error
}

type EventHandler interface {
	HandleEvent(ctx context.Context, name, id string, payload map[string]any) error
}

type scheduledServer struct {
	pluginv1.UnimplementedScheduledTaskServer
	s Scheduler
}

func (x scheduledServer) Run(ctx context.Context, req *pluginv1.RunScheduledTaskRequest) (*pluginv1.RunScheduledTaskResponse, error) {
	return &pluginv1.RunScheduledTaskResponse{}, x.s.RunScheduled(ctx, req.GetTaskKey())
}

type eventServer struct {
	pluginv1.UnimplementedEventConsumerServer
	h EventHandler
}

func (x eventServer) HandleEvent(ctx context.Context, req *pluginv1.HandleEventRequest) (*pluginv1.HandleEventResponse, error) {
	var payload map[string]any
	if req.GetPayload() != nil {
		payload = req.GetPayload().AsMap()
	}
	return &pluginv1.HandleEventResponse{}, x.h.HandleEvent(ctx, req.GetEventName(), req.GetEventId(), payload)
}

type Configurer interface {
	Configure(entries map[string]map[string]any)
}

type runtimeServer struct {
	runtimedefault.Server
	manifest *pluginv1.PluginManifest
	app      App
}

func (s *runtimeServer) GetManifest(context.Context, *pluginv1.GetManifestRequest) (*pluginv1.GetManifestResponse, error) {
	return &pluginv1.GetManifestResponse{Manifest: s.manifest}, nil
}

func (s *runtimeServer) Configure(_ context.Context, req *pluginv1.ConfigureRequest) (*pluginv1.ConfigureResponse, error) {
	if c, ok := s.app.(Configurer); ok {
		entries := map[string]map[string]any{}
		for _, e := range req.GetConfig() {
			if e.GetValue() != nil {
				entries[e.GetKey()] = e.GetValue().AsMap()
			}
		}
		c.Configure(entries)
	}
	return &pluginv1.ConfigureResponse{}, nil
}

func Serve(manifestJSON []byte, ui fs.FS, app App) {
	manifest, err := loadManifest(manifestJSON)
	if err != nil {
		panic(err)
	}
	jobs := NewRunner()
	if u, ok := app.(RunnerUser); ok {
		u.UseRunner(jobs)
	}
	servers := sdkruntime.CapabilityServers{
		Runtime:    &runtimeServer{manifest: manifest, app: app},
		HttpRoutes: &Server{App: app, Jobs: jobs, UI: ui},
	}
	if sch, ok := app.(Scheduler); ok {
		servers.ScheduledTask = scheduledServer{s: sch}
	}
	if h, ok := app.(EventHandler); ok {
		servers.EventConsumer = eventServer{h: h}
	}
	sdkruntime.Serve(sdkruntime.ServeConfig{Servers: servers})
}

func loadManifest(manifestJSON []byte) (*pluginv1.PluginManifest, error) {
	manifest, err := publicmanifest.Load(manifestJSON)
	if err != nil {
		return nil, fmt.Errorf("load embedded manifest: %w", err)
	}
	executablePath, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve executable path: %w", err)
	}
	binaryData, err := os.ReadFile(executablePath)
	if err != nil {
		return nil, fmt.Errorf("read executable %q: %w", executablePath, err)
	}
	checksum := sha256.Sum256(binaryData)
	manifest.Checksum = hex.EncodeToString(checksum[:])
	if len(manifest.GetSupportedPlatforms()) == 0 {
		manifest.SupportedPlatforms = []*pluginv1.SupportedPlatform{{Os: goruntime.GOOS, Arch: goruntime.GOARCH}}
	}
	return manifest, nil
}
