package provision

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

type DirLister interface {
	Children(ctx context.Context, dir string) ([]string, error)
}

var skipDirs = map[string]bool{
	"proc": true, "sys": true, "dev": true, "etc": true, "usr": true, "lib": true, "lib64": true,
	"var": true, "bin": true, "sbin": true, "boot": true, "run": true, "tmp": true, "config": true,
	"command": true, "package": true, "opt": true, "root": true, "home": true, "transcode": true,
}

const (
	maxSearchDepth = 5
	maxListCalls   = 60
)

type PathReport struct {
	Maps      []PathMap
	Notes     []string
	Unmatched []string
}

func segments(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

type finder struct {
	fs    DirLister
	cache map[string][]string
	calls int
}

func (f *finder) children(ctx context.Context, dir string) ([]string, error) {
	if c, ok := f.cache[dir]; ok {
		return c, nil
	}
	if f.calls >= maxListCalls {
		return nil, nil
	}
	f.calls++
	c, err := f.fs.Children(ctx, dir)
	if err != nil {
		if dir == "/" || ctx.Err() != nil {
			return nil, err
		}
		f.cache[dir] = nil
		return nil, nil
	}
	f.cache[dir] = c
	return c, nil
}

func (f *finder) exists(ctx context.Context, p string) (bool, error) {
	cur := "/"
	for _, seg := range segments(p) {
		kids, err := f.children(ctx, cur)
		if err != nil {
			return false, nil
		}
		found := false
		for _, k := range kids {
			if k == seg {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
		cur = path.Join(cur, seg)
	}
	return true, nil
}

func (f *finder) candidates(ctx context.Context, targets, roots map[string]bool) ([]string, error) {
	var out []string
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		kids, err := f.children(ctx, dir)
		if err != nil {
			return err
		}
		for _, k := range kids {
			if depth == 0 && skipDirs[strings.ToLower(k)] {
				continue
			}
			full := path.Join(dir, k)
			if targets[strings.ToLower(k)] {
				out = append(out, full)
				continue
			}
			if roots[strings.ToLower(k)] {
				continue
			}
			if depth+1 < maxSearchDepth {
				if err := walk(full, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk("/", 0)
}

func score(plexPath, siloPath string) (ci, exact int) {
	a, b := segments(plexPath), segments(siloPath)
	for i, j := 1, 1; i <= len(a) && j <= len(b); i, j = i+1, j+1 {
		x, y := a[len(a)-i], b[len(b)-j]
		if !strings.EqualFold(x, y) {
			break
		}
		ci++
	}
	for i, j := 1, 1; i <= len(a) && j <= len(b); i, j = i+1, j+1 {
		if a[len(a)-i] != b[len(b)-j] {
			break
		}
		exact++
	}
	return ci, exact
}

func parent(p string) string {
	d := path.Dir(p)
	if d == "." {
		return "/"
	}
	return d
}

func InferPathMaps(ctx context.Context, plexPaths []string, fs DirLister, manual []PathMap) (PathReport, error) {
	f := &finder{fs: fs, cache: map[string][]string{}}
	var rep PathReport
	targets := map[string]bool{}
	roots := map[string]bool{}
	for _, p := range plexPaths {
		if segs := segments(p); len(segs) > 0 {
			roots[strings.ToLower(segs[len(segs)-1])] = true
		}
	}
	var todo []string
	for _, p := range plexPaths {
		if MapPath(p, manual) != p {
			continue
		}
		ok, err := f.exists(ctx, p)
		if err != nil {
			return rep, err
		}
		if ok {
			continue
		}
		segs := segments(p)
		if len(segs) == 0 {
			continue
		}
		todo = append(todo, p)
		targets[strings.ToLower(segs[len(segs)-1])] = true
	}
	if len(todo) == 0 {
		return rep, nil
	}
	cands, err := f.candidates(ctx, targets, roots)
	if err != nil {
		return rep, err
	}
	byFrom := map[string]string{}
	conflict := map[string]bool{}
	exactMaps := map[string]string{}
	sort.Strings(todo)
	for _, p := range todo {
		last := strings.ToLower(segments(p)[len(segments(p))-1])
		best, bestScore, ties := "", 0, 0
		for _, c := range cands {
			if strings.ToLower(path.Base(c)) != last {
				continue
			}
			s, _ := score(p, c)
			switch {
			case s > bestScore:
				best, bestScore, ties = c, s, 1
			case s == bestScore:
				ties++
			}
		}
		if best == "" || ties != 1 {
			rep.Unmatched = append(rep.Unmatched, p)
			continue
		}
		if bestScore == 1 {
			count := 0
			for _, c := range cands {
				if strings.ToLower(path.Base(c)) == last {
					count++
				}
			}
			if count != 1 {
				rep.Unmatched = append(rep.Unmatched, p)
				continue
			}
		}
		_, exact := score(p, best)
		if exact == 0 {
			exactMaps[p] = best
			continue
		}
		from, to := parent(p), parent(best)
		if prev, ok := byFrom[from]; ok && prev != to {
			conflict[from] = true
		}
		byFrom[from] = to
	}
	for from, to := range byFrom {
		if conflict[from] {
			continue
		}
		rep.Maps = append(rep.Maps, PathMap{From: from, To: to})
	}
	for _, p := range todo {
		if MapPath(p, rep.Maps) != p {
			continue
		}
		if to, ok := exactMaps[p]; ok {
			rep.Maps = append(rep.Maps, PathMap{From: p, To: to})
		}
	}
	for _, p := range todo {
		if MapPath(p, rep.Maps) != p {
			continue
		}
		unmatched := false
		for _, u := range rep.Unmatched {
			if u == p {
				unmatched = true
			}
		}
		if !unmatched {
			rep.Unmatched = append(rep.Unmatched, p)
		}
	}
	sort.Slice(rep.Maps, func(i, j int) bool { return rep.Maps[i].From < rep.Maps[j].From })
	for _, m := range rep.Maps {
		n := 0
		for _, p := range todo {
			if MapPath(p, []PathMap{m}) != p {
				n++
			}
		}
		rep.Notes = append(rep.Notes, fmt.Sprintf("%s -> %s (%d libraries)", m.From, m.To, n))
	}
	return rep, nil
}
