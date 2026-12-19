package silotarget

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

const (
	recentlyAdded  = "recently_added"
	homeRowLimit   = 20
	homeRowPrefix  = "Recently Added "
	configFilter   = "filter_library_ids"
	configFilterV2 = "library_ids"
)

type NamedLibrary struct {
	ID   string
	Name string
}

type HomeRow struct {
	Title     string
	Libraries []string
}

type RowAction struct {
	Library NamedLibrary
	Title   string
	Create  bool
	Reason  string
}

func (c *Client) Libraries(ctx context.Context) ([]NamedLibrary, error) {
	raws, err := c.rawLibraries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NamedLibrary, 0, len(raws))
	for _, r := range raws {
		var l libraryDTO
		if err := json.Unmarshal(r, &l); err != nil {
			return nil, fmt.Errorf("silo list libraries: decode: %w", err)
		}
		out = append(out, NamedLibrary{ID: l.ID, Name: l.Name})
	}
	return out, nil
}

type sectionList struct {
	Items []struct {
		SectionType string         `json:"section_type"`
		Title       string         `json:"title"`
		Config      map[string]any `json:"config"`
	} `json:"items"`
}

func (c *Client) HomeRows(ctx context.Context) ([]HomeRow, error) {
	var out sectionList
	if err := c.call(ctx, http.MethodGet, "/admin/sections", url.Values{"scope": {"home"}}, nil, &out, "list home rows"); err != nil {
		return nil, err
	}
	var rows []HomeRow
	for _, s := range out.Items {
		if s.SectionType != recentlyAdded {
			continue
		}
		rows = append(rows, HomeRow{Title: s.Title, Libraries: configLibraries(s.Config)})
	}
	return rows, nil
}

func configLibraries(cfg map[string]any) []string {
	var ids []string
	for _, key := range []string{configFilter, configFilterV2} {
		list, _ := cfg[key].([]any)
		for _, v := range list {
			switch n := v.(type) {
			case float64:
				ids = append(ids, strconv.FormatInt(int64(n), 10))
			case string:
				ids = append(ids, n)
			}
		}
	}
	return ids
}

func (c *Client) CreateHomeRow(ctx context.Context, title, libraryID string) error {
	id, err := strconv.ParseInt(libraryID, 10, 64)
	if err != nil {
		return fmt.Errorf("silo create home row: library id %q is not numeric", libraryID)
	}
	body := map[string]any{
		"scope":        "home",
		"section_type": recentlyAdded,
		"title":        title,
		"item_limit":   homeRowLimit,
		"enabled":      true,
		"config":       map[string]any{configFilter: []int64{id}},
	}
	return c.call(ctx, http.MethodPost, "/admin/sections", nil, body, nil, "create home row")
}

func PlanHomeRows(libs []NamedLibrary, rows []HomeRow) []RowAction {
	covered := map[string]string{}
	titles := map[string]bool{}
	for _, r := range rows {
		titles[strings.ToLower(strings.TrimSpace(r.Title))] = true
		for _, id := range r.Libraries {
			covered[id] = r.Title
		}
	}
	var out []RowAction
	for _, l := range libs {
		a := RowAction{Library: l, Title: homeRowPrefix + l.Name}
		switch {
		case strings.EqualFold(l.Name, provision.TemplateName(provision.Movie)) || strings.EqualFold(l.Name, provision.TemplateName(provision.TV)):
			a.Reason = "template library"
		case covered[l.ID] != "":
			a.Reason = "already has row " + strconv.Quote(covered[l.ID])
		case titles[strings.ToLower(a.Title)]:
			a.Reason = "a row with this title exists"
		default:
			a.Create = true
		}
		out = append(out, a)
	}
	return out
}

func (c *Client) RefreshLibrary(ctx context.Context, libraryID, mode string) error {
	return c.call(ctx, http.MethodPost, "/libraries/"+url.PathEscape(libraryID)+"/refresh-metadata", nil, map[string]string{"mode": mode}, nil, "refresh library")
}
