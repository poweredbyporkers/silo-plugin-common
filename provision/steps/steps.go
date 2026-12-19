package steps

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
	"github.com/poweredbyporkers/silo-plugin-common/provision/plexsource"
	"github.com/poweredbyporkers/silo-plugin-common/provision/silotarget"
)

func PrintPlan(out io.Writer, p provision.Plan) {
	fmt.Fprintln(out, "LIBRARIES")
	for _, a := range p.Libraries {
		line := fmt.Sprintf("  %-7s %-6s %-32s %s", a.Op, a.Library.Type, a.Library.Name, strings.Join(a.Library.Paths, ", "))
		if a.Reason != "" {
			line += "  (" + a.Reason + ")"
		}
		fmt.Fprintln(out, line)
	}
	fmt.Fprintln(out, "USERS")
	for _, a := range p.Users {
		var flags []string
		if a.User.Admin {
			flags = append(flags, "admin")
		}
		if a.User.Kids {
			flags = append(flags, "kids")
		}
		if a.Placeholder {
			flags = append(flags, "placeholder email")
		}
		fmt.Fprintf(out, "  %-7s %-24s %-34s libraries=%d %s\n", a.Op, a.User.Name, a.User.Email, len(a.User.Libraries), strings.Join(flags, ","))
	}
	if len(p.Warnings) > 0 {
		fmt.Fprintln(out, "WARNINGS")
		for _, w := range p.Warnings {
			fmt.Fprintln(out, "  "+w)
		}
	}
}

func Rows(ctx context.Context, tgt *silotarget.Client, yes bool, out io.Writer) error {
	libs, err := tgt.Libraries(ctx)
	if err != nil {
		return err
	}
	rows, err := tgt.HomeRows(ctx)
	if err != nil {
		return err
	}
	actions := silotarget.PlanHomeRows(libs, rows)
	created, failed := 0, 0
	for i, a := range actions {
		report(out, "Home rows", i, len(actions))
		if !a.Create {
			fmt.Fprintf(out, "  skip    %-40s (%s)\n", a.Title, a.Reason)
			continue
		}
		if !yes {
			fmt.Fprintf(out, "  create  %s\n", a.Title)
			continue
		}
		if err := tgt.CreateHomeRow(ctx, a.Title, a.Library.ID); err != nil {
			failed++
			fmt.Fprintf(out, "  FAILED  %-40s %v\n", a.Title, err)
			continue
		}
		created++
		fmt.Fprintf(out, "  created %s\n", a.Title)
	}
	if !yes {
		fmt.Fprintln(out, "\nplan only; add --yes to create these rows")
		return nil
	}
	fmt.Fprintf(out, "\ncreated %d home rows\n", created)
	if failed > 0 {
		return fmt.Errorf("%d home rows failed", failed)
	}
	return nil
}

func Match(ctx context.Context, src *plexsource.Client, tgt *silotarget.Client, names map[string]string, out io.Writer) error {
	if err := tgt.UsePrimaryProfile(ctx); err != nil {
		return err
	}
	libs, err := tgt.Libraries(ctx)
	if err != nil {
		return err
	}
	byName := map[string]string{}
	for _, l := range libs {
		byName[strings.ToLower(strings.TrimSpace(l.Name))] = l.ID
	}
	report(out, "Reading Plex titles", 0, 0)
	groups, err := src.Titles(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%-32s %7s %7s %7s %9s\n", "LIBRARY", "PLEX", "BY ID", "BY NAME", "UNMATCHED")
	for i, g := range groups {
		report(out, "Checking matching: "+g.Library, i, len(groups))
		id, ok := byName[siloName(names, g.Library)]
		if !ok {
			fmt.Fprintf(out, "%-32s %7d  not on silo\n", g.Library, len(g.Titles))
			continue
		}
		have, err := tgt.Titles(ctx, id)
		if err != nil {
			return err
		}
		rep := provision.Match(g.Titles, have)
		fmt.Fprintf(out, "%-32s %7d %7d %7d %9d   (silo has %d)\n", g.Library, rep.Total, rep.ByID, rep.ByTitle, len(rep.Unmatched), len(have))
		for _, d := range rep.Disagree {
			fmt.Fprintf(out, "    ID match but titles differ: %s\n", d)
		}
		for i, t := range rep.Unmatched {
			if i == 15 {
				fmt.Fprintf(out, "    ... and %d more\n", len(rep.Unmatched)-i)
				break
			}
			fmt.Fprintf(out, "    %s (%d)\n", t.Name, t.Year)
		}
	}
	return nil
}

func Collections(ctx context.Context, src *plexsource.Client, tgt *silotarget.Client, yes bool, only string, names map[string]string, out io.Writer) error {
	if err := tgt.UsePrimaryProfile(ctx); err != nil {
		return err
	}
	libs, err := tgt.Libraries(ctx)
	if err != nil {
		return err
	}
	libByName := map[string]string{}
	for _, l := range libs {
		libByName[strings.ToLower(strings.TrimSpace(l.Name))] = l.ID
	}
	existing, err := tgt.Collections(ctx)
	if err != nil {
		return err
	}
	have := map[string]silotarget.CollectionRef{}
	for _, e := range existing {
		have[silotarget.CollectionKey(e.LibraryID, e.Title)] = e
	}
	report(out, "Reading Plex collections", 0, 0)
	cols, err := src.Collections(ctx)
	if err != nil {
		return err
	}
	indexes := map[string]provision.Index{}
	created, skipped, missing, failed := 0, 0, 0, 0
	for i, col := range cols {
		report(out, "Collections: "+col.Title, i, len(cols))
		if only != "" && !strings.Contains(strings.ToLower(col.Title), strings.ToLower(only)) {
			continue
		}
		if len(col.Members) == 0 {
			fmt.Fprintf(out, "  skip    %-40s (empty in Plex)\n", col.Title)
			skipped++
			continue
		}
		libID, ok := libByName[siloName(names, col.Library)]
		if !ok {
			fmt.Fprintf(out, "  skip    %-40s (library %q not visible to this user)\n", col.Title, col.Library)
			skipped++
			continue
		}
		prior, dup := have[silotarget.CollectionKey(libID, col.Title)]
		if dup && prior.Items >= len(col.Members) {
			fmt.Fprintf(out, "  skip    %-40s (already exists in %s)\n", col.Title, col.Library)
			skipped++
			continue
		}
		ix, ok := indexes[libID]
		if !ok {
			titles, err := tgt.Titles(ctx, libID)
			if err != nil {
				return err
			}
			ix = provision.NewIndex(titles)
			indexes[libID] = ix
		}
		var ids, lost []string
		for _, m := range col.Members {
			if t, ok := ix.Find(m); ok && t.ID != "" {
				ids = append(ids, t.ID)
			} else {
				lost = append(lost, fmt.Sprintf("%s (%d)", m.Name, m.Year))
			}
		}
		missing += len(lost)
		verb := "create "
		if yes {
			verb = "created"
		}
		fmt.Fprintf(out, "  %s %-40s %-20s members %d/%d\n", verb, col.Title, col.Library, len(ids), len(col.Members))
		for _, l := range lost {
			fmt.Fprintf(out, "            no match: %s\n", l)
		}
		if !yes {
			created++
			continue
		}
		id := prior.ID
		if !dup {
			var err error
			id, err = tgt.CreateCollection(ctx, libID, col.Title)
			if err != nil {
				failed++
				fmt.Fprintf(out, "  FAILED  %s: %v\n", col.Title, err)
				continue
			}
		}
		for pos, item := range ids {
			if err := tgt.AddCollectionItem(ctx, id, item, pos); err != nil {
				failed++
				fmt.Fprintf(out, "  FAILED  add %s to %s: %v\n", item, col.Title, err)
			}
		}
		created++
	}
	fmt.Fprintf(out, "\n%d collections %s, %d skipped, %d members unmatched\n", created, map[bool]string{true: "created", false: "to create"}[yes], skipped, missing)
	if !yes {
		fmt.Fprintln(out, "plan only; add --yes to create them")
	}
	if failed > 0 {
		return fmt.Errorf("%d writes failed", failed)
	}
	return nil
}

func siloName(names map[string]string, plexName string) string {
	k := strings.ToLower(strings.TrimSpace(plexName))
	if m, ok := names[k]; ok {
		return strings.ToLower(m)
	}
	return k
}

type LibrarySource interface {
	Libraries(ctx context.Context) ([]provision.Library, error)
}

func PathMaps(ctx context.Context, src LibrarySource, fs provision.DirLister, manual []provision.PathMap, out io.Writer) ([]provision.PathMap, error) {
	report(out, "Finding path rewrites", 0, 0)
	libs, err := src.Libraries(ctx)
	if err != nil {
		return manual, err
	}
	var paths []string
	for _, l := range libs {
		paths = append(paths, l.Paths...)
	}
	rep, err := provision.InferPathMaps(ctx, paths, fs, manual)
	if err != nil {
		fmt.Fprintf(out, "PATH REWRITES: could not read Silo's folders (%v); using only the ones you set\n", err)
		return manual, nil
	}
	if len(rep.Maps) > 0 || len(rep.Unmatched) > 0 {
		fmt.Fprintln(out, "PATH REWRITES (found automatically)")
		for _, n := range rep.Notes {
			fmt.Fprintln(out, "  "+n)
		}
		for _, u := range rep.Unmatched {
			fmt.Fprintf(out, "  no matching folder on Silo for %s\n", u)
		}
		fmt.Fprintln(out)
	}
	return append(append([]provision.PathMap{}, manual...), rep.Maps...), nil
}

func RefreshArtwork(ctx context.Context, tgt *silotarget.Client, yes bool, out io.Writer) error {
	libs, err := tgt.Libraries(ctx)
	if err != nil {
		return err
	}
	queued, failed := 0, 0
	for i, l := range libs {
		report(out, "Queuing library refreshes", i, len(libs))
		if strings.EqualFold(l.Name, provision.TemplateName(provision.Movie)) || strings.EqualFold(l.Name, provision.TemplateName(provision.TV)) {
			continue
		}
		if !yes {
			fmt.Fprintf(out, "  refresh %s\n", l.Name)
			continue
		}
		if err := tgt.RefreshLibrary(ctx, l.ID, "full"); err != nil {
			failed++
			fmt.Fprintf(out, "  FAILED  %-40s %v\n", l.Name, err)
			continue
		}
		queued++
		fmt.Fprintf(out, "  queued  %s\n", l.Name)
	}
	if !yes {
		fmt.Fprintln(out, "\nplan only; nothing was refreshed")
		return nil
	}
	fmt.Fprintf(out, "\nqueued %d library refreshes; Silo reads the poster, backdrop and logo files the exporter wrote beside your media\n", queued)
	if failed > 0 {
		return fmt.Errorf("%d library refreshes failed", failed)
	}
	return nil
}
