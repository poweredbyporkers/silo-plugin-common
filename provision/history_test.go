package provision

import "testing"

func TestResolveHistoryMatchesPlexUsersAndSiloProfiles(t *testing.T) {
	external := []ExternalUser{{ID: "11", Name: "PoweredByPorkers"}, {ID: "22", Name: "plexuser4"}}
	profiles := []SiloProfile{
		{UserID: "1", Username: "owner", ProfileID: "p1", ProfileName: "The Owners"},
		{UserID: "2", Username: "ali", ProfileID: "p2", ProfileName: "Alice & Bea"},
		{UserID: "3", Username: "a", ProfileID: "p3", ProfileName: "Twin"},
		{UserID: "4", Username: "b", ProfileID: "p4", ProfileName: "twin"},
	}
	pairs := []HistoryPair{
		{Name: "me", PlexAccount: "poweredbyporkers", SiloAccount: "p1"},
		{Name: "alice", PlexAccount: "plexuser4", SiloAccount: "alice & bea"},
		{Name: "ghost", PlexAccount: "nobody", SiloAccount: "p1"},
		{Name: "twin", PlexAccount: "plexuser4", SiloAccount: "Twin"},
		{Name: "missing", PlexAccount: "plexuser4", SiloAccount: "nope"},
	}
	got := ResolveHistory(pairs, external, profiles)
	if !got[0].OK() || got[0].External.ID != "11" || got[0].Profile.UserID != "1" {
		t.Errorf("me: %+v", got[0])
	}
	if !got[1].OK() || got[1].Profile.ProfileID != "p2" {
		t.Errorf("alice: %+v", got[1])
	}
	for _, i := range []int{2, 3, 4} {
		if got[i].OK() {
			t.Errorf("%s should have a problem", got[i].Pair.Name)
		}
	}
}

func TestPairImportsUsesPrimaryProfileByUsernameOrEmail(t *testing.T) {
	profiles := []SiloProfile{
		{UserID: "1", Username: "bob", Email: "bob@example.com", ProfileID: "p1", ProfileName: "bob", Primary: true},
		{UserID: "1", Username: "bob", Email: "bob@example.com", ProfileID: "p1b", ProfileName: "Bob Jr", Primary: false},
		{UserID: "2", Username: "sam-silo", Email: "sam@example.com", ProfileID: "p2", ProfileName: "sam", Primary: true},
	}
	targets := []ImportTarget{
		{Name: "Bob", Email: "x@example.com", Token: "t1"},
		{Name: "sam", Email: "SAM@example.com", Token: "t2"},
		{Name: "ghost", Token: "t3"},
	}
	pairs, skipped := PairImports(targets, profiles)
	if len(pairs) != 2 || pairs[0].SiloAccount != "p1" || pairs[0].PlexToken != "t1" || pairs[1].SiloAccount != "p2" {
		t.Fatalf("pairs=%+v", pairs)
	}
	if len(skipped) != 1 || skipped[0] != "ghost" {
		t.Fatalf("skipped=%v", skipped)
	}
}
