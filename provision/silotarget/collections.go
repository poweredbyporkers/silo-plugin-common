package silotarget

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type CollectionRef struct {
	ID        string
	Title     string
	LibraryID string
	Items     int
}

type collectionList struct {
	Items []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		LibraryID string `json:"library_id"`
		ItemCount int    `json:"item_count"`
	} `json:"items"`
}

func (c *Client) Collections(ctx context.Context) ([]CollectionRef, error) {
	var out collectionList
	if err := c.call(ctx, http.MethodGet, "/admin/collections", nil, nil, &out, "list collections"); err != nil {
		return nil, err
	}
	refs := make([]CollectionRef, 0, len(out.Items))
	for _, i := range out.Items {
		refs = append(refs, CollectionRef{ID: i.ID, Title: i.Title, LibraryID: i.LibraryID, Items: i.ItemCount})
	}
	return refs, nil
}

func (c *Client) CreateCollection(ctx context.Context, libraryID, title string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	body := map[string]any{"title": title, "library_id": libraryID}
	if err := c.call(ctx, http.MethodPost, "/admin/collections", nil, body, &out, "create collection"); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", fmt.Errorf("silo create collection: no id in response")
	}
	return out.ID, nil
}

func (c *Client) AddCollectionItem(ctx context.Context, collectionID, itemID string, position int) error {
	path := "/admin/collections/" + url.PathEscape(collectionID) + "/items/" + url.PathEscape(itemID)
	return c.call(ctx, http.MethodPut, path, nil, map[string]any{"position": position}, nil, "add collection item")
}

func CollectionKey(libraryID, title string) string {
	return libraryID + "\x00" + strings.ToLower(strings.TrimSpace(title))
}
