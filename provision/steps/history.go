package steps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
	"github.com/poweredbyporkers/silo-plugin-common/provision/silotarget"
)

const HistorySourceName = "Plex (Amelia)"

type HistoryOptions struct {
	Pairs     []provision.HistoryPair
	SourceURL string
	PlexToken string
	Users     []string
	All       bool
	Yes       bool
}

type TokenSource interface {
	ImportTargets(ctx context.Context) ([]provision.ImportTarget, error)
}

func AutoPairs(ctx context.Context, src TokenSource, tgt *silotarget.Client, out io.Writer, only ...string) ([]provision.HistoryPair, error) {
	targets, err := src.ImportTargets(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := tgt.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	pairs, skipped := provision.PairImports(targets, profiles)
	for _, name := range skipped {
		if len(only) > 0 && !selected(name, only, false) {
			continue
		}
		fmt.Fprintf(out, "  no Silo user for Plex user %q; skipped\n", name)
	}
	return pairs, nil
}

func selected(name string, only []string, all bool) bool {
	if all {
		return true
	}
	for _, o := range only {
		if strings.EqualFold(o, name) {
			return true
		}
	}
	return false
}

func printRun(out io.Writer, run silotarget.HistoryRun) {
	fmt.Fprintf(out, "  done: %s, history %d, progress %d, ratings %d, watchlist %d, unmatched %d, skipped %d\n",
		run.Status, run.HistoryCreated, run.ProgressUpdated, run.RatingsImported, run.WatchlistAdded, run.Unmatched, run.Skipped)
	for _, u := range run.UnmatchedSamples {
		fmt.Fprintf(out, "    unmatched: %s (%d) %s\n", u.Title, u.Year, u.Reason)
	}
	for _, w := range run.Warnings {
		fmt.Fprintln(out, "    warning:", w)
	}
	if run.Error != "" {
		fmt.Fprintln(out, "  error:", run.Error)
	}
}

func personalImports(ctx context.Context, o HistoryOptions, pairs []provision.HistoryPair, profiles []provision.SiloProfile, tgt *silotarget.Client, out io.Writer) ([]string, error) {
	fmt.Fprintln(out, "PERSONAL IMPORTS (own Plex token; brings resume points)")
	var failed []string
	for i, p := range pairs {
		report(out, "History import: "+p.Name, i, len(pairs))
		prof, problem := provision.ResolveProfile(profiles, p.SiloAccount)
		if problem != "" {
			fmt.Fprintf(out, "  %-12s plex %-20s SKIP: %s\n", p.Name, p.PlexAccount, problem)
			continue
		}
		pick := selected(p.Name, o.Users, o.All)
		line := fmt.Sprintf("  %-12s plex %-20s silo profile %s", p.Name, p.PlexAccount, prof.ProfileName)
		if pick {
			line += "  [import]"
		}
		fmt.Fprintln(out, line)
		if !o.Yes || !pick {
			continue
		}
		run, err := importAs(ctx, tgt, prof, o.SourceURL, p.PlexToken, p.Name, out)
		if err != nil {
			return failed, fmt.Errorf("%s: %w", p.Name, err)
		}
		printRun(out, run)
		if run.Error != "" {
			failed = append(failed, p.Name)
		}
	}
	return failed, nil
}

func History(ctx context.Context, o HistoryOptions, tgt *silotarget.Client, out io.Writer) error {
	pairs := o.Pairs
	if len(pairs) == 0 {
		return errors.New("no config user has both a plex account and a silo account")
	}
	state, err := tgt.HistoryImportState(ctx)
	if err != nil {
		return err
	}
	if state != "available" {
		return fmt.Errorf("silo history import is %q; enable it in Silo first", state)
	}
	profiles, err := tgt.Profiles(ctx)
	if err != nil {
		return err
	}
	var personal, admin []provision.HistoryPair
	for _, p := range pairs {
		if p.PlexToken != "" {
			personal = append(personal, p)
		} else {
			admin = append(admin, p)
		}
	}
	if o.Yes && len(o.Users) == 0 && !o.All {
		return errors.New("choose who to import with --history-user NAME (repeatable) or --history-all")
	}
	var failed []string
	if len(personal) > 0 {
		f, err := personalImports(ctx, o, personal, profiles, tgt, out)
		if err != nil {
			return err
		}
		failed = f
	}
	if len(admin) == 0 {
		if len(failed) > 0 {
			return fmt.Errorf("import failed for %s", strings.Join(failed, ", "))
		}
		if !o.Yes {
			fmt.Fprintln(out, "\nplan only; add --yes with --history-user NAME (or --history-all) to import")
		}
		return nil
	}
	fmt.Fprintln(out, "\nADMIN MAPPING IMPORTS (no Plex token for these users; finished plays only)")
	pairs = admin
	sources, err := tgt.HistorySources(ctx)
	if err != nil {
		return err
	}
	var src *silotarget.HistorySource
	for i, s := range sources {
		if s.Type == "plex" && (s.Name == HistorySourceName || strings.TrimRight(s.BaseURL, "/") == strings.TrimRight(o.SourceURL, "/")) {
			src = &sources[i]
			break
		}
	}
	var external []provision.ExternalUser
	var mappings []silotarget.HistoryMapping
	switch {
	case src == nil:
		fmt.Fprintf(out, "SOURCE  would create %q -> %s (sends the Plex token to Silo)\n", HistorySourceName, o.SourceURL)
	case !src.HasToken:
		return fmt.Errorf("history source %q exists without a token; set one in Silo first", src.Name)
	default:
		fmt.Fprintf(out, "SOURCE  %q -> %s (exists)\n", src.Name, src.BaseURL)
		if external, err = tgt.HistorySourceUsers(ctx, src.ID); err != nil {
			return err
		}
		if mappings, err = tgt.HistoryMappings(ctx, src.ID); err != nil {
			return err
		}
	}

	var targets []provision.HistoryTarget
	if src != nil {
		targets = provision.ResolveHistory(pairs, external, profiles)
	}
	fmt.Fprintln(out, "USERS")
	if src == nil {
		for _, p := range pairs {
			fmt.Fprintf(out, "  %-12s plex %-20s silo %s\n", p.Name, p.PlexAccount, p.SiloAccount)
		}
		fmt.Fprintln(out, "\nrun again with --yes to create the source; mappings and imports follow on the next run")
		if !o.Yes {
			return nil
		}
		if o.PlexToken == "" {
			return errors.New("no plex token to give Silo")
		}
		created, err := tgt.CreateHistorySource(ctx, HistorySourceName, o.SourceURL, o.PlexToken)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "created source %s\n", created.ID)
		return nil
	}
	mapped := map[string]string{}
	for _, m := range mappings {
		mapped[m.ExternalUserID+"\x00"+m.SiloProfileID] = m.ID
	}
	for _, t := range targets {
		line := fmt.Sprintf("  %-12s plex %-20s silo %s", t.Pair.Name, t.Pair.PlexAccount, t.Pair.SiloAccount)
		switch {
		case !t.OK():
			line += "  SKIP: " + t.Problem
		case mapped[t.External.ID+"\x00"+t.Profile.ProfileID] != "":
			line += "  mapped"
		default:
			line += "  needs mapping"
		}
		if t.OK() && selected(t.Pair.Name, o.Users, o.All) {
			line += "  [import]"
		}
		fmt.Fprintln(out, line)
	}
	if !o.Yes {
		fmt.Fprintln(out, "\nplan only; add --yes with --history-user NAME (or --history-all) to import")
		return nil
	}
	if len(o.Users) == 0 && !o.All {
		return errors.New("choose who to import with --history-user NAME (repeatable) or --history-all")
	}
	for _, t := range targets {
		if !t.OK() || !selected(t.Pair.Name, o.Users, o.All) {
			continue
		}
		id := mapped[t.External.ID+"\x00"+t.Profile.ProfileID]
		if id == "" {
			m, err := tgt.CreateHistoryMapping(ctx, src.ID, t.External, t.Profile.UserID, t.Profile.ProfileID)
			if err != nil {
				return err
			}
			id = m.ID
		}
		run, err := tgt.RunHistoryMapping(ctx, id)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\n%s: import started\n", t.Pair.Name)
		last := ""
		run, err = tgt.WaitHistoryRun(ctx, run.ID, 5*time.Second, func(r silotarget.HistoryRun) {
			report(out, fmt.Sprintf("History import: %s (%s, %d fetched, %d matched)", t.Pair.Name, r.Status, r.Fetched, r.Matched), 0, 0)
			if s := fmt.Sprintf("%s fetched=%d matched=%d", r.Status, r.Fetched, r.Matched); s != last {
				fmt.Fprintln(out, "  "+s)
				last = s
			}
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "  done: %s, history %d, progress %d, ratings %d, watchlist %d, unmatched %d, skipped %d\n",
			run.Status, run.HistoryCreated, run.ProgressUpdated, run.RatingsImported, run.WatchlistAdded, run.Unmatched, run.Skipped)
		for _, u := range run.UnmatchedSamples {
			fmt.Fprintf(out, "    unmatched: %s (%d) %s\n", u.Title, u.Year, u.Reason)
		}
		if run.Error != "" {
			fmt.Fprintln(out, "  error:", run.Error)
			failed = append(failed, t.Pair.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("import failed for %s", strings.Join(failed, ", "))
	}
	return nil
}

func importAs(ctx context.Context, tgt *silotarget.Client, prof provision.SiloProfile, plexURL, plexToken, name string, out io.Writer) (silotarget.HistoryRun, error) {
	as, done, err := tgt.ActAs(ctx, prof.UserID, "Amelia Provision history import")
	if err != nil {
		return silotarget.HistoryRun{}, err
	}
	defer done()
	run, err := as.StartPersonalImport(ctx, prof.ProfileID, plexURL, plexToken)
	if err != nil {
		return run, err
	}
	fmt.Fprintf(out, "\n%s: import started\n", name)
	last := ""
	return as.WaitPersonalRun(ctx, prof.ProfileID, run.ID, 5*time.Second, func(r silotarget.HistoryRun) {
		report(out, fmt.Sprintf("History import: %s (%s, %d fetched, %d matched)", name, r.Status, r.Fetched, r.Matched), 0, 0)
		if s := fmt.Sprintf("%s fetched=%d matched=%d", r.Status, r.Fetched, r.Matched); s != last {
			fmt.Fprintln(out, "  "+s)
			last = s
		}
	})
}
