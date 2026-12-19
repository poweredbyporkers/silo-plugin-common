package silotarget

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/poweredbyporkers/silo-plugin-common/apierr"
	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

const apiPrefix = "/api/v2"

var settingKeys = []string{
	"box_set_min_movies",
	"box_sets_enabled",
	"box_sets_in_search",
	"chapter_thumbnails_enabled",
	"intro_detection_enabled",
	"metadata_language",
	"realtime_monitoring",
	"trailer_kinds",
	"trickplay_enabled",
	"trickplay_generate",
}

const (
	maxAttempts = 8
	maxWait     = 60 * time.Second
)

type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
	gap     time.Duration
	profile string
}

type Option func(*Client)

func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

func WithRequestGap(d time.Duration) Option { return func(c *Client) { c.gap = d } }

func New(baseURL, apiKey string, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 60 * time.Second},
		gap:     400 * time.Millisecond,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

func siloType(t provision.LibType) string {
	if t == provision.TV {
		return "series"
	}
	return "movies"
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func retryWait(resp *http.Response, attempt int) time.Duration {
	if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n >= 0 {
		return min(time.Duration(n)*time.Second, maxWait)
	}
	return min(time.Duration(1<<attempt)*time.Second, maxWait)
}

func (c *Client) call(ctx context.Context, method, path string, q url.Values, body, out any, op string) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		payload = b
	}
	return c.send(ctx, method, path, q, "application/json", payload, out, op)
}

func (c *Client) send(ctx context.Context, method, path string, q url.Values, contentType string, payload []byte, out any, op string) error {
	u := c.baseURL + apiPrefix + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	for attempt := 0; ; attempt++ {
		if err := sleep(ctx, c.gap); err != nil {
			return err
		}
		var rdr io.Reader
		if payload != nil {
			rdr = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rdr)
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		if c.profile != "" {
			req.Header.Set("X-Profile-Id", c.profile)
		}
		if payload != nil {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("silo %s: %w", op, err)
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < maxAttempts {
			wait := retryWait(resp, attempt)
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}
		err = decode(resp, op, out)
		resp.Body.Close()
		return err
	}
}

func decode(resp *http.Response, op string, out any) error {
	if err := apierr.CheckStatus(resp, "silo", op); err != nil {
		return err
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("silo %s: decode response: %w", op, err)
	}
	return nil
}

type libraryDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type libraryList struct {
	Items []json.RawMessage `json:"items"`
}

func (c *Client) rawLibraries(ctx context.Context) ([]json.RawMessage, error) {
	var out libraryList
	if err := c.call(ctx, http.MethodGet, "/libraries", nil, nil, &out, "list libraries"); err != nil {
		return nil, err
	}
	return out.Items, nil
}

type userDTO struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type userList struct {
	Items []userDTO `json:"items"`
	Page  struct {
		HasMore    bool   `json:"has_more"`
		NextCursor string `json:"next_cursor"`
	} `json:"page"`
}

func (c *Client) Existing(ctx context.Context) (provision.Existing, error) {
	out := provision.Existing{Libraries: map[string]string{}, Users: map[string]string{}}
	raws, err := c.rawLibraries(ctx)
	if err != nil {
		return out, err
	}
	for _, r := range raws {
		var l libraryDTO
		if err := json.Unmarshal(r, &l); err != nil {
			return out, fmt.Errorf("silo list libraries: decode: %w", err)
		}
		out.Libraries[strings.ToLower(strings.TrimSpace(l.Name))] = l.ID
	}
	cursor := ""
	for {
		q := url.Values{"limit": {"200"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page userList
		if err := c.call(ctx, http.MethodGet, "/admin/users", q, nil, &page, "list users"); err != nil {
			return out, err
		}
		for _, u := range page.Items {
			out.Users[strings.ToLower(strings.TrimSpace(u.Username))] = u.ID
		}
		if !page.Page.HasMore || page.Page.NextCursor == "" {
			return out, nil
		}
		cursor = page.Page.NextCursor
	}
}

type providersDTO struct {
	Levels []struct {
		ContentLevel string `json:"content_level"`
		Entries      []struct {
			CapabilityID         any  `json:"capability_id"`
			Enabled              bool `json:"enabled"`
			PluginInstallationID any  `json:"plugin_installation_id"`
			Priority             int  `json:"priority"`
		} `json:"entries"`
	} `json:"levels"`
}

func (c *Client) Template(ctx context.Context, t provision.LibType) (provision.Settings, error) {
	raws, err := c.rawLibraries(ctx)
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(provision.TemplateName(t))
	for _, r := range raws {
		var l libraryDTO
		if err := json.Unmarshal(r, &l); err != nil {
			return nil, fmt.Errorf("silo list libraries: decode: %w", err)
		}
		if strings.ToLower(strings.TrimSpace(l.Name)) != want {
			continue
		}
		var all map[string]any
		if err := json.Unmarshal(r, &all); err != nil {
			return nil, fmt.Errorf("silo list libraries: decode: %w", err)
		}
		s := provision.Settings{}
		for _, k := range settingKeys {
			if v, ok := all[k]; ok {
				s[k] = v
			}
		}
		var p providersDTO
		if err := c.call(ctx, http.MethodGet, "/libraries/"+url.PathEscape(l.ID)+"/providers", nil, nil, &p, "read template providers"); err != nil {
			return nil, err
		}
		if len(p.Levels) > 0 {
			s["providers"] = map[string]any{"levels": p.Levels}
		}
		return s, nil
	}
	return nil, provision.ErrNoTemplate
}

func (c *Client) CreateLibrary(ctx context.Context, l provision.Library, s provision.Settings) (string, error) {
	body := make(map[string]any, len(s)+3)
	for k, v := range s {
		body[k] = v
	}
	body["name"] = l.Name
	body["paths"] = l.Paths
	body["type"] = siloType(l.Type)
	var out libraryDTO
	if err := c.call(ctx, http.MethodPost, "/libraries", nil, body, &out, "create library"); err != nil {
		return "", err
	}
	return out.ID, nil
}

type libraryMountCheck struct {
	Healthy bool   `json:"healthy"`
	Status  string `json:"status"`
}

func (c *Client) CheckLibrary(ctx context.Context, id string) error {
	var out libraryMountCheck
	if err := c.call(ctx, http.MethodPost, "/libraries/"+url.PathEscape(id)+"/check-mount", nil, nil, &out, "check mount"); err != nil {
		return err
	}
	if !out.Healthy {
		return fmt.Errorf("mount check reports %q", out.Status)
	}
	return nil
}

type profileDTO struct {
	ID string `json:"id"`
}

type profileList struct {
	Items []profileDTO `json:"items"`
}

func (c *Client) CreateUser(ctx context.Context, u provision.User, password string, libraryIDs []string) error {
	role := "user"
	if u.Admin {
		role = "admin"
	}
	if libraryIDs == nil {
		libraryIDs = []string{}
	}
	body := map[string]any{
		"username":                u.Name,
		"email":                   u.Email,
		"password":                password,
		"role":                    role,
		"create_default_profile":  true,
		"default_profile_name":    u.Name,
		"library_ids":             libraryIDs,
		"require_password_change": true,
	}
	var created libraryDTO
	if err := c.call(ctx, http.MethodPost, "/admin/users", nil, body, &created, "create user"); err != nil {
		return err
	}
	if !u.Kids {
		return nil
	}
	base := "/admin/users/" + url.PathEscape(created.ID) + "/profiles"
	var profiles profileList
	if err := c.call(ctx, http.MethodGet, base, nil, nil, &profiles, "list profiles"); err != nil {
		return err
	}
	if len(profiles.Items) == 0 {
		return fmt.Errorf("silo create user: no default profile to mark as child")
	}
	return c.call(ctx, http.MethodPatch, base+"/"+url.PathEscape(profiles.Items[0].ID), nil, map[string]any{"is_child": true}, nil, "mark profile as child")
}
