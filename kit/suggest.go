package kit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
)

func (s *Server) Candidates(origin string) []string {
	var out []string
	if h := sdkruntime.Host(); h != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if info, err := h.GetHostInfo(ctx); err == nil && info != nil {
			out = append(out, info.InternalBaseURL, info.PublicBaseURL)
		}
		cancel()
	}
	return append(out, origin)
}

func cleanBase(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

var probeClient = &http.Client{Timeout: 3 * time.Second}

func reachable(ctx context.Context, base string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2/auth/password-policy", nil)
	if err != nil {
		return false
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 500
}

func SuggestSilo(ctx context.Context, candidates []string) string {
	seen := map[string]bool{}
	for _, c := range candidates {
		base := cleanBase(c)
		if base == "" || seen[base] {
			continue
		}
		seen[base] = true
		if reachable(ctx, base) {
			return base
		}
	}
	return ""
}

func withSuggestion(ctx context.Context, settings any, candidates []string) any {
	b, err := json.Marshal(settings)
	if err != nil {
		return settings
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return settings
	}
	if v, _ := m["silo_url"].(string); v != "" {
		return m
	}
	if s := SuggestSilo(ctx, candidates); s != "" {
		m["suggested_silo_url"] = s
	}
	return m
}

func withProblems(settings any, problems []string) any {
	b, err := json.Marshal(settings)
	if err != nil {
		return settings
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return settings
	}
	if len(problems) > 0 {
		m["problems"] = problems
	}
	return m
}
