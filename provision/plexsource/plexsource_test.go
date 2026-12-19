package plexsource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

const sectionsBody = `<MediaContainer>
<Directory key="1" type="movie" title="Movies"><Location path="/mnt/movies"/></Directory>
<Directory key="2" type="show" title="TV"><Location path="/mnt/tv"/><Location path="/mnt/tv2"/></Directory>
<Directory key="3" type="artist" title="Music"><Location path="/mnt/music"/></Directory>
</MediaContainer>`

const usersBody = `<MediaContainer>
<User id="10" title="Bob" username="bob" email="bob@example.com" restricted="0" filterMovies="" filterTelevision=""/>
<User id="11" title="Kid" username="" email="" restricted="1" filterMovies="contentRating=G" filterTelevision=""/>
</MediaContainer>`

const sharedBody = `<MediaContainer>
<SharedServer userID="10" username="bob" email="bob@example.com" allLibraries="0" accessToken="bob-token">
<Section title="Movies" type="movie" shared="1"/><Section title="TV" type="show" shared="0"/><Section title="Music" type="artist" shared="1"/>
</SharedServer>
<SharedServer userID="11" username="" email="" allLibraries="1"/>
</MediaContainer>`

func fake(t *testing.T) *httptest.Server {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-Plex-Token"))
		switch {
		case r.URL.Path == "/library/sections":
			_, _ = w.Write([]byte(sectionsBody))
		case r.URL.Path == "/identity":
			_, _ = w.Write([]byte(`<MediaContainer machineIdentifier="mid1"/>`))
		case r.URL.Path == "/api/v2/user":
			_, _ = w.Write([]byte(`<user username="owner" email="owner@example.com"/>`))
		case r.URL.Path == "/api/users":
			_, _ = w.Write([]byte(usersBody))
		case r.URL.Path == "/api/servers/mid1/shared_servers":
			_, _ = w.Write([]byte(sharedBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		for _, tok := range seen {
			if tok != "tok" {
				t.Errorf("request carried token %q", tok)
			}
		}
	})
	return srv
}

func TestLibrariesKeepsMovieAndTVWithPaths(t *testing.T) {
	srv := fake(t)
	libs, err := New(srv.URL, "tok", WithPlexTV(srv.URL)).Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 2 || libs[0].Type != provision.Movie || libs[1].Type != provision.TV || len(libs[1].Paths) != 2 {
		t.Errorf("libs = %+v", libs)
	}
}

func TestUsersMapSharesOwnerAndRestrictions(t *testing.T) {
	srv := fake(t)
	users, err := New(srv.URL, "tok", WithPlexTV(srv.URL)).Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 3 {
		t.Fatalf("users = %+v", users)
	}
	owner, bob, kid := users[0], users[1], users[2]
	if !owner.Admin || owner.Name != "owner" || len(owner.Libraries) != 2 {
		t.Errorf("owner = %+v", owner)
	}
	if bob.Admin || len(bob.Libraries) != 1 || bob.Libraries[0] != "Movies" {
		t.Errorf("bob = %+v", bob)
	}
	if !kid.Kids || kid.Name != "Kid" || len(kid.Libraries) != 2 || len(kid.Notes) != 1 || !strings.Contains(kid.Notes[0], "contentRating=G") {
		t.Errorf("kid = %+v", kid)
	}
}

func TestImportTargetsUseOwnerTokenAndEachSharedUsersToken(t *testing.T) {
	srv := fake(t)
	c := New(srv.URL, "tok", WithPlexTV(srv.URL))
	got, err := c.ImportTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []provision.ImportTarget{
		{Name: "owner", Email: "owner@example.com", Token: "tok"},
		{Name: "bob", Email: "bob@example.com", Token: "bob-token"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("targets=%+v", got)
	}
}
