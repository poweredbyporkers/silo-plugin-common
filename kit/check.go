package kit

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

var checkClient = &http.Client{Timeout: 8 * time.Second}

func probe(ctx context.Context, url string, header map[string]string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := checkClient.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func (c Conn) Check(ctx context.Context) []string {
	var problems []string
	if c.SiloURL != "" && c.SiloKey != "" {
		code, err := probe(ctx, c.SiloURL+"/api/v2/admin/users?limit=1", map[string]string{"Authorization": "Bearer " + c.SiloKey, "Accept": "application/json"})
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("cannot reach Silo at %s: %v", c.SiloURL, err))
		case code == http.StatusUnauthorized:
			problems = append(problems, fmt.Sprintf("Silo at %s rejected the admin API key; it may be mistyped or belong to a different Silo", c.SiloURL))
		case code == http.StatusForbidden:
			problems = append(problems, fmt.Sprintf("the API key works at %s but its account is not an admin", c.SiloURL))
		case code >= 400:
			problems = append(problems, fmt.Sprintf("Silo at %s answered %d to the key check", c.SiloURL, code))
		}
	}
	if c.PlexURL != "" && c.PlexToken != "" {
		code, err := probe(ctx, c.PlexURL+"/library/sections", map[string]string{"X-Plex-Token": c.PlexToken})
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("cannot reach Plex at %s: %v", c.PlexURL, err))
		case code == http.StatusUnauthorized:
			problems = append(problems, fmt.Sprintf("Plex at %s rejected the token", c.PlexURL))
		case code >= 400:
			problems = append(problems, fmt.Sprintf("Plex at %s answered %d to the token check", c.PlexURL, code))
		}
	}
	return problems
}
