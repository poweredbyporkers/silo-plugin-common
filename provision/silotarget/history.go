package silotarget

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

type HistorySource struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"source_type"`
	BaseURL  string `json:"base_url"`
	Enabled  bool   `json:"enabled"`
	HasToken bool   `json:"has_admin_token"`
}

type HistoryMapping struct {
	ID             string `json:"id"`
	SourceID       string `json:"source_id"`
	ExternalUserID string `json:"external_user_id"`
	SiloUserID     string `json:"silo_user_id"`
	SiloProfileID  string `json:"silo_profile_id"`
}

type HistoryRun struct {
	ID                string `json:"id"`
	Status            string `json:"status"`
	Terminal          bool   `json:"terminal"`
	Error             string `json:"error_message"`
	Fetched           int    `json:"fetched"`
	Matched           int    `json:"matched"`
	Unmatched         int    `json:"unmatched"`
	Skipped           int    `json:"skipped"`
	HistoryCreated    int    `json:"history_created"`
	ProgressUpdated   int    `json:"progress_updated"`
	RatingsImported   int    `json:"ratings_imported"`
	WatchlistAdded    int    `json:"watchlist_added"`
	FavoritesImported int    `json:"favorites_imported"`
	Warnings          []string
	UnmatchedSamples  []struct {
		Title  string `json:"title"`
		Year   int    `json:"year"`
		Reason string `json:"reason"`
	} `json:"unmatched_samples"`
}

type page struct {
	Items []json.RawMessage `json:"items"`
	Page  struct {
		HasMore    bool   `json:"has_more"`
		NextCursor string `json:"next_cursor"`
	} `json:"page"`
}

func (c *Client) pages(ctx context.Context, path string, q url.Values, op string, each func(json.RawMessage) error) error {
	return c.pagesWith(ctx, path, q, op, true, each)
}

func (c *Client) pagesWith(ctx context.Context, path string, q url.Values, op string, paged bool, each func(json.RawMessage) error) error {
	cursor := ""
	for {
		qq := url.Values{}
		for k, v := range q {
			qq[k] = v
		}
		if paged {
			qq.Set("limit", "100")
		}
		if cursor != "" {
			qq.Set("cursor", cursor)
		}
		var p page
		if err := c.call(ctx, http.MethodGet, path, qq, nil, &p, op); err != nil {
			return err
		}
		for _, raw := range p.Items {
			if err := each(raw); err != nil {
				return err
			}
		}
		if !paged || !p.Page.HasMore || p.Page.NextCursor == "" {
			return nil
		}
		cursor = p.Page.NextCursor
	}
}

func list[T any](ctx context.Context, c *Client, path string, q url.Values, op string) ([]T, error) {
	return listWith[T](ctx, c, path, q, op, true)
}

func listWith[T any](ctx context.Context, c *Client, path string, q url.Values, op string, paged bool) ([]T, error) {
	var out []T
	err := c.pagesWith(ctx, path, q, op, paged, func(raw json.RawMessage) error {
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return fmt.Errorf("silo %s: decode: %w", op, err)
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

func (c *Client) HistoryImportState(ctx context.Context) (string, error) {
	var out struct {
		State string `json:"state"`
	}
	err := c.call(ctx, http.MethodGet, "/admin/history-imports/capabilities", nil, nil, &out, "history import capabilities")
	return out.State, err
}

func (c *Client) HistorySources(ctx context.Context) ([]HistorySource, error) {
	return list[HistorySource](ctx, c, "/admin/history-import-sources", nil, "list history sources")
}

func (c *Client) CreateHistorySource(ctx context.Context, name, baseURL, token string) (HistorySource, error) {
	var out HistorySource
	body := map[string]any{"name": name, "source_type": "plex", "base_url": baseURL, "admin_token": token, "enabled": true, "sort_order": 0}
	err := c.call(ctx, http.MethodPost, "/admin/history-import-sources", nil, body, &out, "create history source")
	return out, err
}

func (c *Client) HistorySourceUsers(ctx context.Context, sourceID string) ([]provision.ExternalUser, error) {
	return list[provision.ExternalUser](ctx, c, "/admin/history-imports/sources/"+url.PathEscape(sourceID)+"/users", nil, "list source users")
}

func (c *Client) HistoryMappings(ctx context.Context, sourceID string) ([]HistoryMapping, error) {
	return list[HistoryMapping](ctx, c, "/admin/history-imports/mappings", url.Values{"source_id": {sourceID}}, "list history mappings")
}

func (c *Client) CreateHistoryMapping(ctx context.Context, sourceID string, ext provision.ExternalUser, siloUserID, profileID string) (HistoryMapping, error) {
	var out HistoryMapping
	body := map[string]any{
		"source_id": sourceID, "external_user_id": ext.ID, "external_user_name": ext.Name,
		"silo_user_id": siloUserID, "silo_profile_id": profileID,
	}
	err := c.call(ctx, http.MethodPost, "/admin/history-imports/mappings", nil, body, &out, "create history mapping")
	return out, err
}

func (c *Client) RunHistoryMapping(ctx context.Context, mappingID string) (HistoryRun, error) {
	var out HistoryRun
	err := c.call(ctx, http.MethodPost, "/admin/history-imports/mappings/"+url.PathEscape(mappingID)+"/run", nil, map[string]any{}, &out, "start history import")
	return out, err
}

func (c *Client) HistoryRunStatus(ctx context.Context, runID string) (HistoryRun, error) {
	var out HistoryRun
	err := c.call(ctx, http.MethodGet, "/admin/history-imports/runs/"+url.PathEscape(runID), nil, nil, &out, "read history import")
	return out, err
}

func (c *Client) ForProfile(profileID string) *Client {
	cp := *c
	cp.profile = profileID
	return &cp
}

func (c *Client) StartPersonalImport(ctx context.Context, profileID, plexURL, plexToken string) (HistoryRun, error) {
	var out HistoryRun
	body := map[string]any{"source": "plex", "profile_id": profileID, "plex_base_url": plexURL, "plex_token": plexToken}
	err := c.ForProfile(profileID).call(ctx, http.MethodPost, "/history-imports/runs", nil, body, &out, "start personal history import")
	return out, err
}

func (c *Client) PersonalRunStatus(ctx context.Context, profileID, runID string) (HistoryRun, error) {
	var out HistoryRun
	err := c.ForProfile(profileID).call(ctx, http.MethodGet, "/history-imports/runs/"+url.PathEscape(runID), nil, nil, &out, "read personal history import")
	return out, err
}

func (c *Client) WaitHistoryRun(ctx context.Context, runID string, every time.Duration, progress func(HistoryRun)) (HistoryRun, error) {
	return c.waitRun(ctx, c.HistoryRunStatus, runID, every, progress)
}

func (c *Client) WaitPersonalRun(ctx context.Context, profileID, runID string, every time.Duration, progress func(HistoryRun)) (HistoryRun, error) {
	return c.waitRun(ctx, func(ctx context.Context, id string) (HistoryRun, error) {
		return c.PersonalRunStatus(ctx, profileID, id)
	}, runID, every, progress)
}

func (c *Client) waitRun(ctx context.Context, status func(context.Context, string) (HistoryRun, error), runID string, every time.Duration, progress func(HistoryRun)) (HistoryRun, error) {
	for {
		run, err := status(ctx, runID)
		if err != nil {
			return run, err
		}
		if progress != nil {
			progress(run)
		}
		if run.Terminal {
			return run, nil
		}
		if err := sleep(ctx, every); err != nil {
			return run, err
		}
	}
}

func (c *Client) Profiles(ctx context.Context) ([]provision.SiloProfile, error) {
	users, err := list[struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Email    string `json:"email"`
	}](ctx, c, "/admin/users", nil, "list users")
	if err != nil {
		return nil, err
	}
	var out []provision.SiloProfile
	for _, u := range users {
		profiles, err := listWith[struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Primary bool   `json:"is_primary"`
		}](ctx, c, "/admin/users/"+url.PathEscape(u.ID)+"/profiles", nil, "list profiles", false)
		if err != nil {
			return nil, err
		}
		for _, p := range profiles {
			out = append(out, provision.SiloProfile{UserID: u.ID, Username: u.Username, Email: u.Email, ProfileID: p.ID, ProfileName: p.Name, Primary: p.Primary})
		}
	}
	return out, nil
}

func (c *Client) Children(ctx context.Context, dir string) ([]string, error) {
	var names []string
	cursor := ""
	for pageNo := 0; pageNo < 5; pageNo++ {
		q := url.Values{"limit": {"200"}, "path": {dir}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var out struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
			Page struct {
				HasMore    bool   `json:"has_more"`
				NextCursor string `json:"next_cursor"`
			} `json:"page"`
		}
		if err := c.call(ctx, http.MethodGet, "/admin/filesystem/browse", q, nil, &out, "browse "+dir); err != nil {
			return nil, err
		}
		for _, i := range out.Items {
			names = append(names, i.Name)
		}
		if !out.Page.HasMore || out.Page.NextCursor == "" {
			break
		}
		cursor = out.Page.NextCursor
	}
	return names, nil
}

func (c *Client) withKey(key string) *Client {
	cp := *c
	cp.apiKey = key
	return &cp
}

func (c *Client) ActAs(ctx context.Context, userID, label string) (*Client, func(), error) {
	var out struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := c.call(ctx, http.MethodPost, "/admin/api-keys", nil, map[string]any{"label": label, "user_id": userID}, &out, "create a temporary key for the user"); err != nil {
		return nil, func() {}, err
	}
	if out.Key == "" || out.ID == "" {
		return nil, func() {}, fmt.Errorf("silo create a temporary key for the user: no key in the response")
	}
	done := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = c.call(ctx, http.MethodDelete, "/admin/api-keys/"+url.PathEscape(out.ID), nil, nil, nil, "delete the temporary key")
	}
	return c.withKey(out.Key), done, nil
}
