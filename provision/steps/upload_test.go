package steps

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
	"github.com/poweredbyporkers/silo-plugin-common/provision/plexsource"
	"github.com/poweredbyporkers/silo-plugin-common/provision/silotarget"
)

type fakeArt struct{ fetched []string }

func (f *fakeArt) Art(context.Context) ([]plexsource.ArtLibrary, error) {
	return []plexsource.ArtLibrary{{Library: "Movies", Titles: []plexsource.ArtTitle{
		{Title: provision.Title{Name: "Heat", Year: 1995, IDs: map[string]string{"tmdb": "949"}}, Key: "11", Poster: "/p/1", Backdrop: "/b/1"},
		{Title: provision.Title{Name: "Nowhere", Year: 2001}, Poster: "/p/2"},
	}}, {Library: "Elsewhere"}}, nil
}

func (f *fakeArt) ArtItem(ctx context.Context, key string) (plexsource.ArtLibrary, bool, error) {
	libs, _ := f.Art(ctx)
	for _, l := range libs {
		for _, t := range l.Titles {
			if t.Key == key {
				return plexsource.ArtLibrary{Library: l.Library, Titles: []plexsource.ArtTitle{t}}, true, nil
			}
		}
	}
	return plexsource.ArtLibrary{}, false, nil
}

func (f *fakeArt) Image(_ context.Context, path string) ([]byte, error) {
	f.fetched = append(f.fetched, path)
	return []byte("img" + path), nil
}

type memArt map[string]string

func (m memArt) Get(k string) string { return m[k] }
func (m memArt) Set(k, v string)     { m[k] = v }
func (m memArt) Flush() error        { return nil }

func TestUploadArtworkSendsMatchedImagesOnceAndPlanWritesNothing(t *testing.T) {
	var uploads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p1","is_primary":true}]}`))
		case r.URL.Path == "/api/v2/libraries":
			_, _ = w.Write([]byte(`{"items":[{"id":"1","name":"Movies"}]}`))
		case r.URL.Path == "/api/v2/catalog":
			_, _ = w.Write([]byte(`{"items":[{"content_id":"c9","title":"Heat","year":1995,"tmdb_id":"949","type":"movie"}],"page":{"has_more":false}}`))
		case strings.HasSuffix(r.URL.Path, "/images/upload"):
			_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			mr := multipart.NewReader(r.Body, params["boundary"])
			var slot, body string
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(p)
				if p.FormName() == "type" {
					slot = string(b)
				} else {
					body = string(b)
				}
			}
			uploads = append(uploads, r.URL.Path+" "+slot+" "+body)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	tgt := silotarget.New(srv.URL, "k", silotarget.WithRequestGap(0))
	src := &fakeArt{}
	state := memArt{}
	var out bytes.Buffer
	if err := UploadArtwork(context.Background(), src, tgt, nil, state, false, &out); err != nil || len(uploads) != 0 || len(src.fetched) != 0 {
		t.Fatalf("plan wrote: err=%v uploads=%v out=%s", err, uploads, out.String())
	}
	if !strings.Contains(out.String(), "to upload 2") || !strings.Contains(out.String(), "no match: Nowhere (2001)") {
		t.Fatalf("plan output: %s", out.String())
	}
	if err := UploadArtwork(context.Background(), src, tgt, nil, state, true, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(uploads, "|") != "/api/v2/admin/items/c9/images/upload poster img/p/1|/api/v2/admin/items/c9/images/upload backdrop img/b/1" {
		t.Fatalf("uploads=%v", uploads)
	}
	uploads = nil
	out.Reset()
	if err := UploadArtwork(context.Background(), src, tgt, nil, state, true, &out); err != nil || len(uploads) != 0 || !strings.Contains(out.String(), "unchanged 2") {
		t.Fatalf("second run must skip unchanged art: uploads=%v out=%s", uploads, out.String())
	}
}

func TestUploadArtworkScopedToChangedPlexItems(t *testing.T) {
	var uploads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p1","is_primary":true}]}`))
		case r.URL.Path == "/api/v2/libraries":
			_, _ = w.Write([]byte(`{"items":[{"id":"1","name":"Movies"}]}`))
		case r.URL.Path == "/api/v2/catalog":
			_, _ = w.Write([]byte(`{"items":[{"content_id":"c9","title":"Heat","year":1995,"tmdb_id":"949","type":"movie"}],"page":{"has_more":false}}`))
		case strings.HasSuffix(r.URL.Path, "/images/upload"):
			uploads++
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	tgt := silotarget.New(srv.URL, "k", silotarget.WithRequestGap(0))
	var out bytes.Buffer
	err := UploadArtworkScoped(context.Background(), &fakeArt{}, tgt, nil, memArt{}, ArtScope{PlexKeys: []string{"11", "404"}}, true, &out)
	if err != nil || uploads != 2 || strings.Contains(out.String(), "Nowhere") {
		t.Fatalf("err=%v uploads=%d out=%s", err, uploads, out.String())
	}
	uploads = 0
	err = UploadArtworkScoped(context.Background(), &fakeArt{}, tgt, nil, memArt{}, ArtScope{SiloLibraries: map[string]bool{"2": true}}, true, &out)
	if err != nil || uploads != 0 {
		t.Fatalf("a scan of another library must upload nothing: err=%v uploads=%d", err, uploads)
	}
}
