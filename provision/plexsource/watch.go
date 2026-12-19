package plexsource

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/poweredbyporkers/silo-plugin-common/apierr"
)

const (
	libraryIdentifier = "com.plexapp.plugins.library"
	stateProcessed    = 5
)

type timelineEntry struct {
	Identifier string          `json:"identifier"`
	ItemID     json.RawMessage `json:"itemID"`
	State      json.RawMessage `json:"state"`
}

type notification struct {
	Type          string          `json:"type"`
	TimelineEntry []timelineEntry `json:"TimelineEntry"`
	Container     *struct {
		Type          string          `json:"type"`
		TimelineEntry []timelineEntry `json:"TimelineEntry"`
	} `json:"NotificationContainer"`
}

func rawString(r json.RawMessage) string {
	s := strings.Trim(strings.TrimSpace(string(r)), `"`)
	return s
}

func ChangedItems(data []byte) []string {
	var n notification
	if json.Unmarshal(data, &n) != nil {
		return nil
	}
	entries := n.TimelineEntry
	if n.Container != nil {
		entries = append(entries, n.Container.TimelineEntry...)
	}
	var out []string
	for _, e := range entries {
		if e.Identifier != "" && e.Identifier != libraryIdentifier {
			continue
		}
		if st, err := strconv.Atoi(rawString(e.State)); err != nil || st != stateProcessed {
			continue
		}
		if id := rawString(e.ItemID); id != "" && id != "null" {
			out = append(out, id)
		}
	}
	return out
}

func (c *Client) Watch(ctx context.Context, connected func(), changed func(key string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.serverURL+"/:/eventsource/notifications?filters=timeline", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Plex-Token", c.token)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := (&http.Client{Transport: c.http.Transport}).Do(req)
	if err != nil {
		return fmt.Errorf("plex notifications: %w", err)
	}
	defer resp.Body.Close()
	if err := apierr.CheckStatus(resp, "plex", "notifications"); err != nil {
		return err
	}
	if connected != nil {
		connected()
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		case line == "":
			if data.Len() > 0 {
				for _, k := range ChangedItems([]byte(data.String())) {
					changed(k)
				}
				data.Reset()
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("plex notifications: %w", err)
	}
	return fmt.Errorf("plex notifications: stream ended")
}
