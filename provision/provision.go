package provision

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

var (
	ErrNoTemplate = errors.New("template library missing on target")
)

type LibType string

const (
	Movie LibType = "movie"
	TV    LibType = "tv"
)

func TemplateName(t LibType) string { return "template-" + string(t) }

type Library struct {
	Name  string
	Type  LibType
	Paths []string
}

type User struct {
	Name      string
	Email     string
	Admin     bool
	Libraries []string
	Kids      bool
	MaxRating string
	Notes     []string
}

type Settings map[string]any

type Existing struct {
	Libraries map[string]string
	Users     map[string]string
}

type Source interface {
	Libraries(ctx context.Context) ([]Library, error)
	Users(ctx context.Context) ([]User, error)
}

type Target interface {
	Existing(ctx context.Context) (Existing, error)
	Template(ctx context.Context, t LibType) (Settings, error)
	CreateLibrary(ctx context.Context, l Library, s Settings) (string, error)
	CreateUser(ctx context.Context, u User, password string, libraryIDs []string) error
}

type MountChecker interface {
	CheckLibrary(ctx context.Context, id string) error
}

type Op string

const (
	OpCreate Op = "create"
	OpExists Op = "exists"
	OpSkip   Op = "skip"
)

type LibraryAction struct {
	Library Library
	Op      Op
	Reason  string
}

type UserAction struct {
	User        User
	Op          Op
	Reason      string
	Placeholder bool
}

type Plan struct {
	Libraries []LibraryAction
	Users     []UserAction
	Warnings  []string
	Templates map[LibType]Settings
	Aliases   map[string]string
}

const PlaceholderDomain = "amelia.invalid"

func key(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func isTemplate(name string) bool {
	k := key(name)
	return k == TemplateName(Movie) || k == TemplateName(TV)
}

func placeholderEmail(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String() + "@" + PlaceholderDomain
}

type PathMap struct {
	From string
	To   string
}

type Options struct {
	PlaceholderEmails bool
	PathMaps          []PathMap
	LibraryNames      map[string]string
	Users             []string
	IgnoreUsers       []string
	OnlyChosen        bool
}

func ParsePathMap(s string) (PathMap, error) {
	from, to, ok := strings.Cut(s, "=")
	from, to = strings.TrimRight(strings.TrimSpace(from), "/"), strings.TrimRight(strings.TrimSpace(to), "/")
	if !ok || from == "" || to == "" {
		return PathMap{}, fmt.Errorf("path map %q must look like /old/prefix=/new/prefix", s)
	}
	return PathMap{From: from, To: to}, nil
}

func MapPath(p string, maps []PathMap) string {
	best := -1
	for i, m := range maps {
		if (p == m.From || strings.HasPrefix(p, m.From+"/")) && (best < 0 || len(m.From) > len(maps[best].From)) {
			best = i
		}
	}
	if best < 0 {
		return p
	}
	return maps[best].To + strings.TrimPrefix(p, maps[best].From)
}

func Build(ctx context.Context, src Source, tgt Target) (Plan, error) {
	return BuildWith(ctx, src, tgt, Options{})
}

func BuildWith(ctx context.Context, src Source, tgt Target, opts Options) (Plan, error) {
	libs, err := src.Libraries(ctx)
	if err != nil {
		return Plan{}, fmt.Errorf("read source libraries: %w", err)
	}
	users, err := src.Users(ctx)
	if err != nil {
		return Plan{}, fmt.Errorf("read source users: %w", err)
	}
	have, err := tgt.Existing(ctx)
	if err != nil {
		return Plan{}, fmt.Errorf("read target: %w", err)
	}

	plan := Plan{Templates: make(map[LibType]Settings), Aliases: make(map[string]string)}
	known := make(map[string]bool)
	var missing []string

	for _, l := range libs {
		mapped := make([]string, len(l.Paths))
		for i, p := range l.Paths {
			mapped[i] = MapPath(p, opts.PathMaps)
		}
		l.Paths = mapped
		switch {
		case isTemplate(l.Name):
			plan.Libraries = append(plan.Libraries, LibraryAction{Library: l, Op: OpSkip, Reason: "template name is reserved"})
		case len(l.Paths) == 0:
			plan.Libraries = append(plan.Libraries, LibraryAction{Library: l, Op: OpSkip, Reason: "source library has no paths"})
		default:
			known[key(l.Name)] = true
			if renamed, ok := opts.LibraryNames[key(l.Name)]; ok {
				if _, there := have.Libraries[key(renamed)]; there {
					plan.Aliases[key(l.Name)] = key(renamed)
					plan.Libraries = append(plan.Libraries, LibraryAction{Library: l, Op: OpExists, Reason: "already on target as " + renamed})
					continue
				}
			}
			if _, ok := have.Libraries[key(l.Name)]; ok {
				plan.Libraries = append(plan.Libraries, LibraryAction{Library: l, Op: OpExists, Reason: "already on target"})
				continue
			}
			if _, ok := plan.Templates[l.Type]; !ok {
				s, err := tgt.Template(ctx, l.Type)
				if err != nil {
					if errors.Is(err, ErrNoTemplate) {
						if !slices.Contains(missing, TemplateName(l.Type)) {
							missing = append(missing, TemplateName(l.Type))
						}
						plan.Libraries = append(plan.Libraries, LibraryAction{Library: l, Op: OpCreate, Reason: "BLOCKED: " + TemplateName(l.Type) + " is missing on the target"})
						continue
					}
					return Plan{}, fmt.Errorf("read %s: %w", TemplateName(l.Type), err)
				}
				plan.Templates[l.Type] = s
			}
			plan.Libraries = append(plan.Libraries, LibraryAction{Library: l, Op: OpCreate})
		}
	}
	if len(missing) > 0 {
		return plan, fmt.Errorf("%w: create %s on the target first", ErrNoTemplate, strings.Join(missing, " and "))
	}

	var left []string
	if opts.OnlyChosen && len(opts.Users) == 0 {
		for _, u := range users {
			left = append(left, u.Name)
		}
		users = nil
	} else {
		users, left = FilterUsers(users, opts.Users, opts.IgnoreUsers)
	}
	if len(left) > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("%d users left out (not selected or ignored): %s", len(left), strings.Join(left, ", ")))
	}
	for _, u := range users {
		ua := UserAction{User: u}
		var kept, dropped []string
		for _, n := range u.Libraries {
			if known[key(n)] {
				kept = append(kept, n)
			} else {
				dropped = append(dropped, n)
			}
		}
		ua.User.Libraries = kept
		for _, n := range u.Notes {
			plan.Warnings = append(plan.Warnings, u.Name+": "+n)
		}
		if len(dropped) > 0 {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s: not given %s (not a movie or TV library being replicated)", u.Name, strings.Join(dropped, ", ")))
		}
		if opts.PlaceholderEmails || strings.TrimSpace(ua.User.Email) == "" {
			ua.User.Email = placeholderEmail(u.Name)
			ua.Placeholder = true
		}
		if _, ok := have.Users[key(u.Name)]; ok {
			ua.Op, ua.Reason = OpExists, "already on target"
		} else {
			ua.Op = OpCreate
		}
		plan.Users = append(plan.Users, ua)
	}
	return plan, nil
}

type Credential struct {
	User     string
	Email    string
	Password string
}

type Result struct {
	CreatedLibraries []string
	CreatedUsers     []Credential
	Errors           []error
}

func Apply(ctx context.Context, plan Plan, tgt Target) (Result, error) {
	return ApplyWithProgress(ctx, plan, tgt, nil)
}

func ApplyWithProgress(ctx context.Context, plan Plan, tgt Target, progress func(phase string, done, total int)) (Result, error) {
	if progress == nil {
		progress = func(string, int, int) {}
	}
	var res Result
	have, err := tgt.Existing(ctx)
	if err != nil {
		return res, fmt.Errorf("read target: %w", err)
	}
	ids := make(map[string]string, len(have.Libraries))
	for k, v := range have.Libraries {
		ids[k] = v
	}

	for plexName, siloName := range plan.Aliases {
		if id, ok := ids[siloName]; ok {
			ids[plexName] = id
		}
	}

	checker, _ := tgt.(MountChecker)
	for n, a := range plan.Libraries {
		progress("Creating libraries", n, len(plan.Libraries))
		if a.Op != OpCreate {
			continue
		}
		id, err := tgt.CreateLibrary(ctx, a.Library, plan.Templates[a.Library.Type])
		if err != nil {
			return res, fmt.Errorf("create library %q: %w", a.Library.Name, err)
		}
		ids[key(a.Library.Name)] = id
		res.CreatedLibraries = append(res.CreatedLibraries, a.Library.Name)
		if checker != nil {
			if err := checker.CheckLibrary(ctx, id); err != nil {
				res.Errors = append(res.Errors, fmt.Errorf("library %q paths: %w", a.Library.Name, err))
			}
		}
	}

	for n, a := range plan.Users {
		progress("Creating users", n, len(plan.Users))
		if a.Op != OpCreate {
			continue
		}
		var libIDs []string
		for _, n := range a.User.Libraries {
			if id, ok := ids[key(n)]; ok {
				libIDs = append(libIDs, id)
			}
		}
		pw, err := GeneratePassword()
		if err != nil {
			return res, err
		}
		if err := tgt.CreateUser(ctx, a.User, pw, libIDs); err != nil {
			res.Errors = append(res.Errors, fmt.Errorf("create user %q: %w", a.User.Name, err))
			continue
		}
		res.CreatedUsers = append(res.CreatedUsers, Credential{User: a.User.Name, Email: a.User.Email, Password: pw})
	}
	return res, errors.Join(res.Errors...)
}

const passwordAlphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func GeneratePassword() (string, error) {
	const n = 14
	out := make([]byte, n)
	max := big.NewInt(int64(len(passwordAlphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generate password: %w", err)
		}
		out[i] = passwordAlphabet[v.Int64()]
	}
	return string(out), nil
}

func FilterUsers(users []User, only, ignore []string) ([]User, []string) {
	chosen := map[string]bool{}
	for _, n := range only {
		chosen[key(n)] = true
	}
	skip := map[string]bool{}
	for _, n := range ignore {
		skip[key(n)] = true
	}
	var kept []User
	var left []string
	for _, u := range users {
		k := key(u.Name)
		switch {
		case len(chosen) > 0 && !chosen[k], len(chosen) == 0 && skip[k]:
			left = append(left, u.Name)
		default:
			kept = append(kept, u)
		}
	}
	return kept, left
}
