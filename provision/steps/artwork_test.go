package steps

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/poweredbyporkers/silo-plugin-common/provision/silotarget"
)

func TestArtworkRefreshesEveryRealLibraryAndOnlyWhenApplied(t *testing.T) {
	var refreshed []string
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/libraries":
			_, _ = w.Write([]byte(`{"items":[{"id":"1","name":"Movies"},{"id":"2","name":"template-movie"},{"id":"3","name":"TV"}]}`))
		case strings.HasSuffix(r.URL.Path, "/refresh-metadata"):
			b, _ := io.ReadAll(r.Body)
			mode = string(b)
			refreshed = append(refreshed, strings.Split(r.URL.Path, "/")[4])
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	tgt := silotarget.New(srv.URL, "k", silotarget.WithRequestGap(0))
	var out bytes.Buffer
	if err := RefreshArtwork(context.Background(), tgt, false, &out); err != nil || len(refreshed) != 0 {
		t.Fatalf("plan wrote: %v %v", refreshed, err)
	}
	out.Reset()
	if err := RefreshArtwork(context.Background(), tgt, true, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(refreshed, ",") != "1,3" || !strings.Contains(mode, `"full"`) {
		t.Fatalf("refreshed=%v body=%s", refreshed, mode)
	}
}
