package provision

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeFS map[string][]string

func (f fakeFS) Children(_ context.Context, dir string) ([]string, error) {
	kids, ok := f[dir]
	if !ok {
		return nil, errors.New("not found")
	}
	return kids, nil
}

func siloLayout() fakeFS {
	return fakeFS{
		"/":       {"bin", "config", "media", "mnt", "movies", "tv", "usr"},
		"/bin":    {"sh"},
		"/config": {"postgres"},
		"/movies": {"animated", "gen", "bob", "shared"},
		"/tv":     {"animated", "gen", "shared", "cara"},
		"/media":  {},
		"/mnt":    {},
	}
}

func TestInferPathMapsFindsCaseDifferingRoots(t *testing.T) {
	paths := []string{
		"/mnt/user/Movies/shared", "/mnt/user/Movies/animated", "/mnt/user/Movies/gen",
		"/mnt/user/TV/shared", "/mnt/user/TV/gen", "/movies/bob", "/tv/cara",
	}
	rep, err := InferPathMaps(context.Background(), paths, siloLayout(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"/mnt/user/Movies/shared": "/movies/shared", "/mnt/user/Movies/animated": "/movies/animated", "/mnt/user/Movies/gen": "/movies/gen",
		"/mnt/user/TV/shared": "/tv/shared", "/mnt/user/TV/gen": "/tv/gen", "/movies/bob": "/movies/bob", "/tv/cara": "/tv/cara",
	}
	for p, w := range want {
		if got := MapPath(p, rep.Maps); got != w {
			t.Errorf("%s -> %s, want %s (maps %v)", p, got, w, rep.Maps)
		}
	}
	if len(rep.Maps) != 2 || len(rep.Unmatched) != 0 {
		t.Fatalf("maps=%v unmatched=%v notes=%v", rep.Maps, rep.Unmatched, rep.Notes)
	}
}

func TestInferPathMapsLeavesManualAndExistingPathsAlone(t *testing.T) {
	manual := []PathMap{{From: "/mnt/user/Movies", To: "/elsewhere"}}
	rep, err := InferPathMaps(context.Background(), []string{"/mnt/user/Movies/gen", "/movies/gen"}, siloLayout(), manual)
	if err != nil || len(rep.Maps) != 0 || len(rep.Unmatched) != 0 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestInferPathMapsReportsUnknownAndAmbiguousPaths(t *testing.T) {
	fs := siloLayout()
	fs["/tv"] = append(fs["/tv"], "docs")
	fs["/movies"] = append(fs["/movies"], "docs")
	rep, err := InferPathMaps(context.Background(), []string{"/data/Music/classical", "/data/stuff/docs"}, fs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Maps) != 0 || len(rep.Unmatched) != 2 {
		t.Fatalf("maps=%v unmatched=%v", rep.Maps, rep.Unmatched)
	}
}

func TestInferPathMapsUsesExactRewriteWhenOnlyCaseDiffers(t *testing.T) {
	fs := fakeFS{"/": {"data"}, "/data": {"Movies"}}
	rep, err := InferPathMaps(context.Background(), []string{"/mnt/x/movies"}, fs, nil)
	if err != nil || MapPath("/mnt/x/movies", rep.Maps) != "/data/Movies" {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if got := rep.Notes[0]; !strings.Contains(got, "/mnt/x/movies -> /data/Movies") {
		t.Fatalf("note=%q", got)
	}
}

func TestInferPathMapsSurvivesAnUnreadableSubdirectory(t *testing.T) {
	fs := fakeFS{"/": {"data", "locked"}, "/data": {"movies"}}
	rep, err := InferPathMaps(context.Background(), []string{"/mnt/user/movies"}, fs, nil)
	if err != nil || MapPath("/mnt/user/movies", rep.Maps) != "/data/movies" {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

type countingFS struct {
	fakeFS
	calls int
}

func (c *countingFS) Children(ctx context.Context, dir string) ([]string, error) {
	c.calls++
	return c.fakeFS.Children(ctx, dir)
}

func TestInferPathMapsDoesNotWalkIntoLibraryRoots(t *testing.T) {
	fs := &countingFS{fakeFS: siloLayout()}
	for i := 0; i < 500; i++ {
		fs.fakeFS["/movies/bob"] = append(fs.fakeFS["/movies/bob"], "title")
	}
	fs.fakeFS["/movies/bob/title"] = []string{"deep"}
	rep, err := InferPathMaps(context.Background(), []string{"/movies/bob", "/mnt/user/Movies/gen"}, fs, nil)
	if err != nil || MapPath("/mnt/user/Movies/gen", rep.Maps) != "/movies/gen" {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if fs.calls > 12 {
		t.Fatalf("browsed %d folders; library roots must not be walked", fs.calls)
	}
}
