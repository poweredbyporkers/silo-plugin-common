package plexsource

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChangedItemsReadsSettledLibraryEntriesInBothShapes(t *testing.T) {
	flat := `{"TimelineEntry":[{"identifier":"com.plexapp.plugins.library","itemID":12,"state":5},{"identifier":"com.plexapp.plugins.library","itemID":13,"state":0},{"identifier":"other","itemID":14,"state":5}]}`
	wrapped := `{"NotificationContainer":{"type":"timeline","TimelineEntry":[{"identifier":"com.plexapp.plugins.library","itemID":"21","state":"5"}]}}`
	if got := strings.Join(ChangedItems([]byte(flat)), ","); got != "12" {
		t.Fatalf("flat: %s", got)
	}
	if got := strings.Join(ChangedItems([]byte(wrapped)), ","); got != "21" {
		t.Fatalf("wrapped: %s", got)
	}
}

func TestWatchReportsEachChangedItemFromTheStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/:/eventsource/notifications" || r.Header.Get("X-Plex-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: timeline\ndata: {\"TimelineEntry\":[{\"identifier\":\"com.plexapp.plugins.library\",\"itemID\":7,\"state\":5}]}\n\n")
	}))
	defer srv.Close()
	var got []string
	up := false
	err := New(srv.URL, "tok").Watch(context.Background(), func() { up = true }, func(k string) { got = append(got, k) })
	if !up || strings.Join(got, ",") != "7" || err == nil || !strings.Contains(err.Error(), "ended") {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
