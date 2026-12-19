package provision

import (
	"fmt"
	"strings"
	"unicode"
)

type Title struct {
	ID   string
	Name string
	Year int
	IDs  map[string]string
}

type MatchReport struct {
	Total     int
	ByID      int
	ByTitle   int
	Unmatched []Title
	Disagree  []string
}

func normalizeTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func Match(from, to []Title) MatchReport {
	byID := map[string]Title{}
	byName := map[string][]int{}
	for _, t := range to {
		for k, v := range t.IDs {
			if v != "" {
				byID[k+":"+v] = t
			}
		}
		n := normalizeTitle(t.Name)
		byName[n] = append(byName[n], t.Year)
	}
	rep := MatchReport{Total: len(from)}
	for _, t := range from {
		if other, ok := matchedByID(t, byID); ok {
			rep.ByID++
			if !agrees(t, other) {
				rep.Disagree = append(rep.Disagree, fmt.Sprintf("%s (%d) <-> %s (%d)", t.Name, t.Year, other.Name, other.Year))
			}
			continue
		}
		if matchedByName(t, byName) {
			rep.ByTitle++
			continue
		}
		rep.Unmatched = append(rep.Unmatched, t)
	}
	return rep
}

func matchedByID(t Title, ids map[string]Title) (Title, bool) {
	for k, v := range t.IDs {
		if v == "" {
			continue
		}
		if o, ok := ids[k+":"+v]; ok {
			return o, true
		}
	}
	return Title{}, false
}

func agrees(a, b Title) bool {
	x, y := normalizeTitle(a.Name), normalizeTitle(b.Name)
	if x == y || strings.Contains(x, y) || strings.Contains(y, x) {
		return true
	}
	return a.Year != 0 && b.Year != 0 && (a.Year-b.Year > 1 || b.Year-a.Year > 1) == false && len(x) > 0 && false
}

func matchedByName(t Title, names map[string][]int) bool {
	for _, y := range names[normalizeTitle(t.Name)] {
		if t.Year == 0 || y == 0 || y == t.Year || y == t.Year-1 || y == t.Year+1 {
			return true
		}
	}
	return false
}

type Index struct {
	byID   map[string]Title
	byName map[string][]Title
}

func NewIndex(to []Title) Index {
	ix := Index{byID: map[string]Title{}, byName: map[string][]Title{}}
	for _, t := range to {
		for k, v := range t.IDs {
			if v != "" {
				ix.byID[k+":"+v] = t
			}
		}
		n := normalizeTitle(t.Name)
		ix.byName[n] = append(ix.byName[n], t)
	}
	return ix
}

func (ix Index) Find(t Title) (Title, bool) {
	if o, ok := matchedByID(t, ix.byID); ok {
		return o, true
	}
	for _, o := range ix.byName[normalizeTitle(t.Name)] {
		if t.Year == 0 || o.Year == 0 || o.Year == t.Year || o.Year == t.Year-1 || o.Year == t.Year+1 {
			return o, true
		}
	}
	return Title{}, false
}
