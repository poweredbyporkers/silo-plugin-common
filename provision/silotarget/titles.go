package silotarget

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

type accountProfiles struct {
	Items []struct {
		ID      string `json:"id"`
		Primary bool   `json:"is_primary"`
	} `json:"items"`
}

type catalogPage struct {
	Items []struct {
		Content string `json:"content_id"`
		Title   string `json:"title"`
		Year    int    `json:"year"`
		Type    string `json:"type"`
		TMDB    string `json:"tmdb_id"`
		IMDB    string `json:"imdb_id"`
		TVDB    string `json:"tvdb_id"`
		Series  string `json:"series_id"`
	} `json:"items"`
	Page struct {
		HasMore    bool   `json:"has_more"`
		NextCursor string `json:"next_cursor"`
	} `json:"page"`
}

func (c *Client) UsePrimaryProfile(ctx context.Context) error {
	var out accountProfiles
	if err := c.call(ctx, http.MethodGet, "/profiles", nil, nil, &out, "list profiles"); err != nil {
		return err
	}
	for _, p := range out.Items {
		if p.Primary {
			c.profile = p.ID
			return nil
		}
	}
	if len(out.Items) > 0 {
		c.profile = out.Items[0].ID
		return nil
	}
	return errors.New("silo list profiles: none found")
}

func (c *Client) Titles(ctx context.Context, libraryID string) ([]provision.Title, error) {
	var out []provision.Title
	cursor := ""
	for {
		q := url.Values{"library_id": {libraryID}, "limit": {"100"}, "skip_total": {"true"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page catalogPage
		if err := c.call(ctx, http.MethodGet, "/catalog", q, nil, &page, "page catalog"); err != nil {
			return out, err
		}
		for _, it := range page.Items {
			if it.Type != "movie" && it.Type != "series" {
				continue
			}
			ids := map[string]string{"tmdb": it.TMDB, "imdb": it.IMDB, "tvdb": it.TVDB}
			out = append(out, provision.Title{ID: it.Content, Name: it.Title, Year: it.Year, IDs: ids})
		}
		if !page.Page.HasMore || page.Page.NextCursor == "" {
			return out, nil
		}
		cursor = page.Page.NextCursor
	}
}
