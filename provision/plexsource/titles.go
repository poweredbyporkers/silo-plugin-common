package plexsource

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/poweredbyporkers/silo-plugin-common/apierr"
	"net/url"
	"strconv"
	"strings"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

type PlexTitles struct {
	Library string
	Titles  []provision.Title
}

type itemXML struct {
	RatingKey string `xml:"ratingKey,attr"`
	Type      string `xml:"type,attr"`
	Section   string `xml:"librarySectionTitle,attr"`
	Title     string `xml:"title,attr"`
	Year      string `xml:"year,attr"`
	Thumb     string `xml:"thumb,attr"`
	Art       string `xml:"art,attr"`
	Guid      []struct {
		ID string `xml:"id,attr"`
	} `xml:"Guid"`
	Image []struct {
		Type string `xml:"type,attr"`
		URL  string `xml:"url,attr"`
	} `xml:"Image"`
}

func (it itemXML) title() provision.Title {
	t := provision.Title{Name: it.Title, IDs: map[string]string{}}
	t.Year, _ = strconv.Atoi(it.Year)
	for _, g := range it.Guid {
		if k, v, ok := strings.Cut(g.ID, "://"); ok {
			t.IDs[k] = v
		}
	}
	return t
}

func (it itemXML) logo() string {
	for _, im := range it.Image {
		if im.Type == "clearLogo" {
			return im.URL
		}
	}
	return ""
}

type itemsXML struct {
	Section   string    `xml:"librarySectionTitle,attr"`
	Video     []itemXML `xml:"Video"`
	Directory []itemXML `xml:"Directory"`
}

func (c *Client) Titles(ctx context.Context) ([]PlexTitles, error) {
	var sx sectionsXML
	if err := c.get(ctx, c.serverURL, "/library/sections", nil, "list sections", &sx); err != nil {
		return nil, err
	}
	var out []PlexTitles
	for _, d := range sx.Directory {
		if _, ok := libType(d.Type); !ok {
			continue
		}
		var ix itemsXML
		q := url.Values{"includeGuids": {"1"}}
		if err := c.get(ctx, c.serverURL, "/library/sections/"+d.Key+"/all", q, "list items", &ix); err != nil {
			return nil, err
		}
		pt := PlexTitles{Library: d.Title}
		for _, it := range append(ix.Video, ix.Directory...) {
			pt.Titles = append(pt.Titles, it.title())
		}
		out = append(out, pt)
	}
	return out, nil
}

type ArtTitle struct {
	Title    provision.Title
	Key      string
	Poster   string
	Backdrop string
	Logo     string
}

type ArtLibrary struct {
	Library string
	Titles  []ArtTitle
}

func (c *Client) Art(ctx context.Context) ([]ArtLibrary, error) {
	var sx sectionsXML
	if err := c.get(ctx, c.serverURL, "/library/sections", nil, "list sections", &sx); err != nil {
		return nil, err
	}
	var out []ArtLibrary
	for _, d := range sx.Directory {
		if _, ok := libType(d.Type); !ok {
			continue
		}
		var ix itemsXML
		q := url.Values{"includeGuids": {"1"}}
		if err := c.get(ctx, c.serverURL, "/library/sections/"+d.Key+"/all", q, "list items", &ix); err != nil {
			return nil, err
		}
		lib := ArtLibrary{Library: d.Title}
		for _, it := range append(ix.Video, ix.Directory...) {
			a := ArtTitle{Title: it.title(), Key: it.RatingKey, Poster: it.Thumb, Backdrop: it.Art, Logo: it.logo()}
			if a.Logo == "" && it.RatingKey != "" {
				var detail itemsXML
				if err := c.get(ctx, c.serverURL, "/library/metadata/"+url.PathEscape(it.RatingKey), nil, "read item", &detail); err == nil {
					for _, d := range append(detail.Video, detail.Directory...) {
						a.Logo = d.logo()
					}
				}
			}
			lib.Titles = append(lib.Titles, a)
		}
		out = append(out, lib)
	}
	return out, nil
}

func (c *Client) ArtItem(ctx context.Context, key string) (ArtLibrary, bool, error) {
	var ix itemsXML
	if err := c.get(ctx, c.serverURL, "/library/metadata/"+url.PathEscape(key), nil, "read item", &ix); err != nil {
		return ArtLibrary{}, false, err
	}
	for _, it := range append(ix.Video, ix.Directory...) {
		if it.Type != "movie" && it.Type != "show" {
			return ArtLibrary{}, false, nil
		}
		lib := it.Section
		if lib == "" {
			lib = ix.Section
		}
		return ArtLibrary{Library: lib, Titles: []ArtTitle{{Title: it.title(), Key: it.RatingKey, Poster: it.Thumb, Backdrop: it.Art, Logo: it.logo()}}}, true, nil
	}
	return ArtLibrary{}, false, nil
}

func (c *Client) Image(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.serverURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Plex-Token", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("plex read image: %w", err)
	}
	defer resp.Body.Close()
	if err := apierr.CheckStatus(resp, "plex", "read image"); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(resp.Body, 10<<20+1))
}
