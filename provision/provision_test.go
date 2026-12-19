package provision

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeSource struct {
	libs  []Library
	users []User
}

func (f fakeSource) Libraries(context.Context) ([]Library, error) { return f.libs, nil }
func (f fakeSource) Users(context.Context) ([]User, error)        { return f.users, nil }

type createdUser struct {
	user     User
	password string
	libs     []string
}

type fakeTarget struct {
	have      Existing
	templates map[LibType]Settings
	libs      []Library
	users     []createdUser
	failUser  string
	checked   []string
}

func newTarget() *fakeTarget {
	return &fakeTarget{
		have:      Existing{Libraries: map[string]string{}, Users: map[string]string{}},
		templates: map[LibType]Settings{Movie: {"lang": "en"}, TV: {"lang": "en"}},
	}
}

func (f *fakeTarget) Existing(context.Context) (Existing, error) { return f.have, nil }

func (f *fakeTarget) Template(_ context.Context, t LibType) (Settings, error) {
	s, ok := f.templates[t]
	if !ok {
		return nil, ErrNoTemplate
	}
	return s, nil
}

func (f *fakeTarget) CreateLibrary(_ context.Context, l Library, _ Settings) (string, error) {
	f.libs = append(f.libs, l)
	id := "id-" + key(l.Name)
	f.have.Libraries[key(l.Name)] = id
	return id, nil
}

func (f *fakeTarget) CreateUser(_ context.Context, u User, pw string, libs []string) error {
	if u.Name == f.failUser {
		return errors.New("boom")
	}
	f.users = append(f.users, createdUser{u, pw, libs})
	return nil
}

func (f *fakeTarget) CheckLibrary(_ context.Context, id string) error {
	f.checked = append(f.checked, id)
	return nil
}

func sample() fakeSource {
	return fakeSource{
		libs: []Library{
			{Name: "Movies", Type: Movie, Paths: []string{"/data/movies"}},
			{Name: "TV", Type: TV, Paths: []string{"/data/tv"}},
			{Name: "Empty", Type: Movie},
			{Name: "template-movie", Type: Movie, Paths: []string{"/x"}},
		},
		users: []User{
			{Name: "alice", Email: "a@example.com", Libraries: []string{"Movies", "TV", "Music"}},
			{Name: "Kid One", Kids: true, MaxRating: "PG", Libraries: []string{"Movies"}},
		},
	}
}

func TestBuildPlansCreatesSkipsAndPlaceholders(t *testing.T) {
	plan, err := Build(context.Background(), sample(), newTarget())
	if err != nil {
		t.Fatal(err)
	}
	ops := map[string]Op{}
	for _, a := range plan.Libraries {
		ops[a.Library.Name] = a.Op
	}
	if ops["Movies"] != OpCreate || ops["TV"] != OpCreate || ops["Empty"] != OpSkip || ops["template-movie"] != OpSkip {
		t.Errorf("library ops = %v", ops)
	}
	if len(plan.Users) != 2 || plan.Users[1].User.Email != "kid_one@amelia.invalid" || !plan.Users[1].Placeholder {
		t.Errorf("users = %+v", plan.Users)
	}
	if plan.Users[0].Placeholder || len(plan.Users[0].User.Libraries) != 2 {
		t.Errorf("alice = %+v", plan.Users[0])
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "Music") {
		t.Errorf("warnings = %v", plan.Warnings)
	}
}

func TestBuildFailsWhenATemplateIsMissing(t *testing.T) {
	tgt := newTarget()
	delete(tgt.templates, TV)
	_, err := Build(context.Background(), sample(), tgt)
	if !errors.Is(err, ErrNoTemplate) || !strings.Contains(err.Error(), "template-tv") {
		t.Errorf("got %v", err)
	}
}

func TestApplyCreatesInOrderAndIsIdempotent(t *testing.T) {
	tgt := newTarget()
	plan, err := Build(context.Background(), sample(), tgt)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Apply(context.Background(), plan, tgt)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.CreatedLibraries) != 2 || len(res.CreatedUsers) != 2 || len(tgt.checked) != 2 {
		t.Fatalf("res=%+v checked=%v", res, tgt.checked)
	}
	if got := tgt.users[0].libs; len(got) != 2 || got[0] != "id-movies" {
		t.Errorf("alice library ids = %v", got)
	}
	if len(res.CreatedUsers[0].Password) < 12 || res.CreatedUsers[0].Password == res.CreatedUsers[1].Password {
		t.Errorf("passwords = %q %q", res.CreatedUsers[0].Password, res.CreatedUsers[1].Password)
	}

	for _, u := range plan.Users {
		tgt.have.Users[key(u.User.Name)] = "x"
	}
	plan2, err := Build(context.Background(), sample(), tgt)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := Apply(context.Background(), plan2, tgt)
	if err != nil || len(res2.CreatedLibraries) != 0 || len(res2.CreatedUsers) != 0 {
		t.Errorf("second run created things: %+v %v", res2, err)
	}
}

func TestApplyKeepsGoingWhenOneUserFails(t *testing.T) {
	tgt := newTarget()
	tgt.failUser = "alice"
	plan, _ := Build(context.Background(), sample(), tgt)
	res, err := Apply(context.Background(), plan, tgt)
	if err == nil || len(res.CreatedUsers) != 1 || res.CreatedUsers[0].User != "Kid One" {
		t.Errorf("res=%+v err=%v", res, err)
	}
}

func TestPlaceholderEmailsReplaceEveryAddress(t *testing.T) {
	plan, err := BuildWith(context.Background(), sample(), newTarget(), Options{PlaceholderEmails: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range plan.Users {
		if !u.Placeholder || !strings.HasSuffix(u.User.Email, "@"+PlaceholderDomain) {
			t.Errorf("%s kept %q", u.User.Name, u.User.Email)
		}
	}
	if plan.Users[0].User.Email != "alice@amelia.invalid" {
		t.Errorf("alice = %q", plan.Users[0].User.Email)
	}
}

func TestMapPathUsesLongestPrefixOnPathBoundaries(t *testing.T) {
	maps := []PathMap{{"/mnt/user/Movies", "/movies"}, {"/mnt/user/Movies/animated-dc", "/movies/dc"}}
	cases := map[string]string{
		"/mnt/user/Movies/shared":      "/movies/shared",
		"/mnt/user/Movies/animated-dc": "/movies/dc",
		"/mnt/user/Movies":             "/movies",
		"/mnt/user/MoviesExtra/x":      "/mnt/user/MoviesExtra/x",
		"/movies/bob":                "/movies/bob",
	}
	for in, want := range cases {
		if got := MapPath(in, maps); got != want {
			t.Errorf("MapPath(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := ParsePathMap("nonsense"); err == nil {
		t.Error("expected an error for a map without =")
	}
	m, err := ParsePathMap(" /mnt/user/TV/ = /tv/ ")
	if err != nil || m.From != "/mnt/user/TV" || m.To != "/tv" {
		t.Errorf("got %+v %v", m, err)
	}
}

func TestBuildAppliesPathMaps(t *testing.T) {
	plan, err := BuildWith(context.Background(), sample(), newTarget(), Options{PathMaps: []PathMap{{"/data", "/media"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Libraries[0].Library.Paths[0]; got != "/media/movies" {
		t.Errorf("path = %q", got)
	}
}

func TestRenamedLibraryCountsAsExistingAndKeepsUserAccess(t *testing.T) {
	src := fakeSource{
		libs:  []Library{{Name: "Movies (Alice)", Type: Movie, Paths: []string{"/m/s"}}},
		users: []User{{Name: "ali", Email: "s@example.com", Libraries: []string{"Movies (Alice)"}}},
	}
	tgt := newTarget()
	tgt.have.Libraries["movies (alice & bea)"] = "lib9"
	plan, err := BuildWith(context.Background(), src, tgt, Options{LibraryNames: map[string]string{"movies (alice)": "Movies (Alice & Bea)"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Libraries[0].Op != OpExists || !strings.Contains(plan.Libraries[0].Reason, "Alice & Bea") {
		t.Fatalf("libraries=%+v", plan.Libraries)
	}
	res, err := Apply(context.Background(), plan, tgt)
	if err != nil || len(res.CreatedUsers) != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := tgt.users[0].libs; len(got) != 1 || got[0] != "lib9" {
		t.Fatalf("user library ids=%v", got)
	}
}

func TestMissingTemplateStillListsTheBlockedLibrary(t *testing.T) {
	src := fakeSource{libs: []Library{{Name: "TV (Eddie)", Type: TV, Paths: []string{"/tv/x"}}}}
	tgt := newTarget()
	delete(tgt.templates, TV)
	plan, err := BuildWith(context.Background(), src, tgt, Options{})
	if !errors.Is(err, ErrNoTemplate) || len(plan.Libraries) != 1 || !strings.Contains(plan.Libraries[0].Reason, "BLOCKED") {
		t.Fatalf("plan=%+v err=%v", plan.Libraries, err)
	}
}

func TestPlanCanLimitToChosenUsersAndIgnoreOldOnes(t *testing.T) {
	src := fakeSource{
		libs: []Library{{Name: "Movies", Type: Movie, Paths: []string{"/m"}}},
		users: []User{
			{Name: "alice", Email: "a@example.com", Libraries: []string{"Movies"}},
			{Name: "bob", Email: "b@example.com", Libraries: []string{"Movies"}},
			{Name: "Old", Email: "o@example.com", Libraries: []string{"Movies"}},
		},
	}
	names := func(p Plan) []string {
		var out []string
		for _, u := range p.Users {
			out = append(out, u.User.Name)
		}
		return out
	}
	plan, err := BuildWith(context.Background(), src, newTarget(), Options{IgnoreUsers: []string{"old"}})
	if err != nil || strings.Join(names(plan), ",") != "alice,bob" {
		t.Fatalf("ignore: %v %v", names(plan), err)
	}
	plan, _ = BuildWith(context.Background(), src, newTarget(), Options{Users: []string{"BOB"}, IgnoreUsers: []string{"bob"}})
	if strings.Join(names(plan), ",") != "bob" {
		t.Fatalf("explicit choice must beat the ignore list: %v", names(plan))
	}
	found := false
	for _, w := range plan.Warnings {
		found = found || strings.Contains(w, "2 users left out")
	}
	if !found {
		t.Fatalf("warnings=%v", plan.Warnings)
	}
}

func TestOnlyChosenWithNobodyTickedCreatesNoUsers(t *testing.T) {
	src := fakeSource{
		libs:  []Library{{Name: "Movies", Type: Movie, Paths: []string{"/m"}}},
		users: []User{{Name: "alice", Email: "a@example.com", Libraries: []string{"Movies"}}},
	}
	plan, err := BuildWith(context.Background(), src, newTarget(), Options{OnlyChosen: true})
	if err != nil || len(plan.Users) != 0 || len(plan.Libraries) != 1 {
		t.Fatalf("users=%v libs=%v err=%v", plan.Users, plan.Libraries, err)
	}
}
