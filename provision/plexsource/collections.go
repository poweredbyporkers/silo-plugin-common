package plexsource

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

type Collection struct {
	Library string
	Title   string
	Members []provision.Title
}

type collectionsXML struct {
	Directory []struct {
		RatingKey string `xml:"ratingKey,attr"`
		Title     string `xml:"title,attr"`
	} `xml:"Directory"`
}

func (c *Client) Collections(ctx context.Context) ([]Collection, error) {
	var sx sectionsXML
	if err := c.get(ctx, c.serverURL, "/library/sections", nil, "list sections", &sx); err != nil {
		return nil, err
	}
	var out []Collection
	for _, d := range sx.Directory {
		if _, ok := libType(d.Type); !ok {
			continue
		}
		var cx collectionsXML
		if err := c.get(ctx, c.serverURL, "/library/sections/"+d.Key+"/collections", nil, "list collections", &cx); err != nil {
			return nil, err
		}
		for _, col := range cx.Directory {
			var ix itemsXML
			q := url.Values{"includeGuids": {"1"}}
			if err := c.get(ctx, c.serverURL, "/library/collections/"+col.RatingKey+"/children", q, "list collection members", &ix); err != nil {
				return nil, err
			}
			rec := Collection{Library: d.Title, Title: col.Title}
			for _, it := range append(ix.Video, ix.Directory...) {
				t := provision.Title{Name: it.Title, IDs: map[string]string{}}
				t.Year, _ = strconv.Atoi(it.Year)
				for _, g := range it.Guid {
					if k, v, ok := strings.Cut(g.ID, "://"); ok {
						t.IDs[k] = v
					}
				}
				rec.Members = append(rec.Members, t)
			}
			out = append(out, rec)
		}
	}
	return out, nil
}
