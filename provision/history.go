package provision

import (
	"fmt"
	"strings"
)

type ExternalUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SiloProfile struct {
	UserID      string
	Username    string
	Email       string
	ProfileID   string
	ProfileName string
	Primary     bool
}

type ImportTarget struct {
	Name  string
	Email string
	Token string
}

func PairImports(targets []ImportTarget, profiles []SiloProfile) ([]HistoryPair, []string) {
	var pairs []HistoryPair
	var skipped []string
	for _, t := range targets {
		var found *SiloProfile
		for i, p := range profiles {
			if !p.Primary {
				continue
			}
			if strings.EqualFold(p.Username, t.Name) || (t.Email != "" && strings.EqualFold(p.Email, t.Email)) {
				found = &profiles[i]
				break
			}
		}
		if found == nil {
			skipped = append(skipped, t.Name)
			continue
		}
		pairs = append(pairs, HistoryPair{Name: t.Name, PlexAccount: t.Name, SiloAccount: found.ProfileID, PlexToken: t.Token})
	}
	return pairs, skipped
}

type HistoryPair struct {
	Name        string
	PlexAccount string
	SiloAccount string
	PlexToken   string
}

type HistoryTarget struct {
	Pair     HistoryPair
	External ExternalUser
	Profile  SiloProfile
	Problem  string
}

func (t HistoryTarget) OK() bool { return t.Problem == "" }

func ResolveHistory(pairs []HistoryPair, external []ExternalUser, profiles []SiloProfile) []HistoryTarget {
	out := make([]HistoryTarget, 0, len(pairs))
	for _, p := range pairs {
		t := HistoryTarget{Pair: p}
		ext, extOK := findExternal(external, p.PlexAccount)
		prof, profErr := findProfile(profiles, p.SiloAccount)
		switch {
		case !extOK:
			t.Problem = fmt.Sprintf("no Plex user %q on the source", p.PlexAccount)
		case profErr != "":
			t.Problem = profErr
		default:
			t.External, t.Profile = ext, prof
		}
		out = append(out, t)
	}
	return out
}

func findExternal(users []ExternalUser, name string) (ExternalUser, bool) {
	for _, u := range users {
		if strings.EqualFold(u.Name, name) || u.ID == name {
			return u, true
		}
	}
	return ExternalUser{}, false
}

func ResolveProfile(profiles []SiloProfile, account string) (SiloProfile, string) {
	return findProfile(profiles, account)
}

func findProfile(profiles []SiloProfile, account string) (SiloProfile, string) {
	var byName []SiloProfile
	for _, p := range profiles {
		if p.ProfileID == account {
			return p, ""
		}
		if strings.EqualFold(p.ProfileName, account) {
			byName = append(byName, p)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0], ""
	case 0:
		return SiloProfile{}, fmt.Sprintf("no Silo profile %q", account)
	}
	return SiloProfile{}, fmt.Sprintf("Silo profile name %q is ambiguous; use the profile id", account)
}
