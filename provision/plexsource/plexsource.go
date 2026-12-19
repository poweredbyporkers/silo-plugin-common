package plexsource

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/poweredbyporkers/silo-plugin-common/apierr"
	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

const plexTV = "https://plex.tv"

type Client struct {
	serverURL string
	tvURL     string
	token     string
	http      *http.Client
}

type Option func(*Client)

func WithPlexTV(u string) Option { return func(c *Client) { c.tvURL = strings.TrimRight(u, "/") } }

func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

func New(serverURL, token string, opts ...Option) *Client {
	c := &Client{
		serverURL: strings.TrimRight(serverURL, "/"),
		tvURL:     plexTV,
		token:     token,
		http:      &http.Client{Timeout: 60 * time.Second},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

type sectionsXML struct {
	Directory []struct {
		Key      string `xml:"key,attr"`
		Type     string `xml:"type,attr"`
		Title    string `xml:"title,attr"`
		Location []struct {
			Path string `xml:"path,attr"`
		} `xml:"Location"`
	} `xml:"Directory"`
}

type identityXML struct {
	MachineIdentifier string `xml:"machineIdentifier,attr"`
}

type usersXML struct {
	User []struct {
		ID         string `xml:"id,attr"`
		Title      string `xml:"title,attr"`
		Username   string `xml:"username,attr"`
		Email      string `xml:"email,attr"`
		Restricted string `xml:"restricted,attr"`
		Movies     string `xml:"filterMovies,attr"`
		Television string `xml:"filterTelevision,attr"`
	} `xml:"User"`
}

type sharedXML struct {
	Shared []struct {
		UserID       string `xml:"userID,attr"`
		Username     string `xml:"username,attr"`
		Email        string `xml:"email,attr"`
		AllLibraries string `xml:"allLibraries,attr"`
		AccessToken  string `xml:"accessToken,attr"`
		Section      []struct {
			Title  string `xml:"title,attr"`
			Type   string `xml:"type,attr"`
			Shared string `xml:"shared,attr"`
		} `xml:"Section"`
	} `xml:"SharedServer"`
}

type ownerXML struct {
	Username string `xml:"username,attr"`
	Title    string `xml:"title,attr"`
	Email    string `xml:"email,attr"`
}

func (c *Client) get(ctx context.Context, base, path string, q url.Values, op string, out any) error {
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("X-Plex-Token", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("plex %s: %w", op, err)
	}
	defer resp.Body.Close()
	if err := apierr.CheckStatus(resp, "plex", op); err != nil {
		return err
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("plex %s: read: %w", op, err)
	}
	if err := xml.Unmarshal(b, out); err != nil {
		return fmt.Errorf("plex %s: decode: %w", op, err)
	}
	return nil
}

func libType(t string) (provision.LibType, bool) {
	switch t {
	case "movie":
		return provision.Movie, true
	case "show":
		return provision.TV, true
	}
	return "", false
}

func (c *Client) Libraries(ctx context.Context) ([]provision.Library, error) {
	var sx sectionsXML
	if err := c.get(ctx, c.serverURL, "/library/sections", nil, "list sections", &sx); err != nil {
		return nil, err
	}
	var out []provision.Library
	for _, d := range sx.Directory {
		t, ok := libType(d.Type)
		if !ok {
			continue
		}
		l := provision.Library{Name: d.Title, Type: t}
		for _, loc := range d.Location {
			l.Paths = append(l.Paths, loc.Path)
		}
		out = append(out, l)
	}
	return out, nil
}

func (c *Client) Users(ctx context.Context) ([]provision.User, error) {
	var id identityXML
	if err := c.get(ctx, c.serverURL, "/identity", nil, "read identity", &id); err != nil {
		return nil, err
	}
	var owner ownerXML
	if err := c.get(ctx, c.tvURL, "/api/v2/user", nil, "read owner", &owner); err != nil {
		return nil, err
	}
	var ux usersXML
	if err := c.get(ctx, c.tvURL, "/api/users", nil, "list users", &ux); err != nil {
		return nil, err
	}
	var sx sharedXML
	if err := c.get(ctx, c.tvURL, "/api/servers/"+url.PathEscape(id.MachineIdentifier)+"/shared_servers", nil, "list shares", &sx); err != nil {
		return nil, err
	}

	type extra struct {
		restricted bool
		filters    []string
		title      string
	}
	extras := make(map[string]extra, len(ux.User))
	for _, u := range ux.User {
		e := extra{restricted: u.Restricted == "1", title: u.Title}
		if u.Movies != "" {
			e.filters = append(e.filters, "movies: "+u.Movies)
		}
		if u.Television != "" {
			e.filters = append(e.filters, "tv: "+u.Television)
		}
		extras[u.ID] = e
	}

	all, err := c.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	ownerName := owner.Username
	if ownerName == "" {
		ownerName = owner.Title
	}
	users := []provision.User{{Name: ownerName, Email: owner.Email, Admin: true}}
	for _, l := range all {
		users[0].Libraries = append(users[0].Libraries, l.Name)
	}

	for _, s := range sx.Shared {
		name := s.Username
		e := extras[s.UserID]
		if name == "" {
			name = e.title
		}
		u := provision.User{Name: name, Email: s.Email, Kids: e.restricted}
		if s.AllLibraries == "1" {
			for _, l := range all {
				u.Libraries = append(u.Libraries, l.Name)
			}
		} else {
			for _, sec := range s.Section {
				if _, ok := libType(sec.Type); ok && sec.Shared == "1" {
					u.Libraries = append(u.Libraries, sec.Title)
				}
			}
		}
		for _, f := range e.filters {
			u.Notes = append(u.Notes, "Plex content filter not copied ("+f+")")
		}
		users = append(users, u)
	}
	return users, nil
}

func (c *Client) ImportTargets(ctx context.Context) ([]provision.ImportTarget, error) {
	var id identityXML
	if err := c.get(ctx, c.serverURL, "/identity", nil, "read identity", &id); err != nil {
		return nil, err
	}
	var owner ownerXML
	if err := c.get(ctx, c.tvURL, "/api/v2/user", nil, "read owner", &owner); err != nil {
		return nil, err
	}
	var sx sharedXML
	if err := c.get(ctx, c.tvURL, "/api/servers/"+url.PathEscape(id.MachineIdentifier)+"/shared_servers", nil, "list shares", &sx); err != nil {
		return nil, err
	}
	ownerName := owner.Username
	if ownerName == "" {
		ownerName = owner.Title
	}
	out := []provision.ImportTarget{{Name: ownerName, Email: owner.Email, Token: c.token}}
	for _, s := range sx.Shared {
		if s.Username == "" || s.AccessToken == "" {
			continue
		}
		out = append(out, provision.ImportTarget{Name: s.Username, Email: s.Email, Token: s.AccessToken})
	}
	return out, nil
}
