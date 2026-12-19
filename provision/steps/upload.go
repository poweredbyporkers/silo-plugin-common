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

const maxImageBytes = 10 << 20

type ArtState interface {
	Get(key string) string
	Set(key, value string)
	Flush() error
}

type ArtSource interface {
	Art(ctx context.Context) ([]plexsource.ArtLibrary, error)
	ArtItem(ctx context.Context, key string) (plexsource.ArtLibrary, bool, error)
	Image(ctx context.Context, path string) ([]byte, error)
}

type ArtScope struct {
	SiloLibraries map[string]bool
	PlexKeys      []string
}

func UploadArtwork(ctx context.Context, src ArtSource, tgt *silotarget.Client, names map[string]string, state ArtState, yes bool, out io.Writer) error {
	return UploadArtworkScoped(ctx, src, tgt, names, state, ArtScope{}, yes, out)
}

func scopedArt(ctx context.Context, src ArtSource, scope ArtScope) ([]plexsource.ArtLibrary, error) {
	if len(scope.PlexKeys) == 0 {
		return src.Art(ctx)
	}
	byLib := map[string]int{}
	var out []plexsource.ArtLibrary
	for _, k := range scope.PlexKeys {
		item, ok, err := src.ArtItem(ctx, k)
		if err != nil {
			return nil, err
		}
		if !ok || item.Library == "" {
			continue
		}
		i, seen := byLib[item.Library]
		if !seen {
			i = len(out)
			byLib[item.Library] = i
			out = append(out, plexsource.ArtLibrary{Library: item.Library})
		}
		out[i].Titles = append(out[i].Titles, item.Titles...)
	}
	return out, nil
}

func UploadArtworkScoped(ctx context.Context, src ArtSource, tgt *silotarget.Client, names map[string]string, state ArtState, scope ArtScope, yes bool, out io.Writer) error {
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
	report(out, "Reading Plex artwork", 0, 0)
	art, err := scopedArt(ctx, src, scope)
	if err != nil {
		return err
	}
	var todo, done, same, failed, unmatched int
	pending := 0
	for _, lib := range art {
		id, ok := byName[siloName(names, lib.Library)]
		if !ok {
			fmt.Fprintf(out, "%-32s not on Silo; skipped\n", lib.Library)
			continue
		}
		if len(scope.SiloLibraries) > 0 && !scope.SiloLibraries[id] {
			continue
		}
		report(out, "Reading Silo titles: "+lib.Library, 0, 0)
		have, err := tgt.Titles(ctx, id)
		if err != nil {
			return err
		}
		ix := provision.NewIndex(have)
		phase := "Checking artwork: " + lib.Library
		if yes {
			phase = "Uploading artwork: " + lib.Library
		}
		var libTodo, libDone, libSame, libFailed int
		var lost []string
		for n, t := range lib.Titles {
			report(out, phase, n, len(lib.Titles))
			match, ok := ix.Find(t.Title)
			if !ok || match.ID == "" {
				lost = append(lost, fmt.Sprintf("%s (%d)", t.Title.Name, t.Title.Year))
				continue
			}
			for _, slot := range [][2]string{{"poster", t.Poster}, {"backdrop", t.Backdrop}, {"logo", t.Logo}} {
				if slot[1] == "" {
					continue
				}
				k := match.ID + ":" + slot[0]
				if state.Get(k) == slot[1] {
					libSame++
					continue
				}
				if !yes {
					libTodo++
					continue
				}
				if err := ctx.Err(); err != nil {
					_ = state.Flush()
					return err
				}
				img, err := src.Image(ctx, slot[1])
				if err == nil && len(img) > maxImageBytes {
					err = fmt.Errorf("image is over 10 MiB")
				}
				if err == nil {
					err = tgt.UploadImage(ctx, match.ID, slot[0], img)
				}
				if err != nil {
					libFailed++
					fmt.Fprintf(out, "  FAILED  %s %s: %v\n", t.Title.Name, slot[0], err)
					continue
				}
				state.Set(k, slot[1])
				libDone++
				if pending++; pending >= 50 {
					if err := state.Flush(); err != nil {
						return fmt.Errorf("save progress: %w", err)
					}
					pending = 0
				}
			}
		}
		if yes {
			fmt.Fprintf(out, "%-32s uploaded %d, unchanged %d, failed %d, no match %d\n", lib.Library, libDone, libSame, libFailed, len(lost))
		} else {
			fmt.Fprintf(out, "%-32s to upload %d, unchanged %d, no match %d\n", lib.Library, libTodo, libSame, len(lost))
		}
		for i, l := range lost {
			if i == 10 {
				fmt.Fprintf(out, "    ... and %d more without a match\n", len(lost)-i)
				break
			}
			fmt.Fprintf(out, "    no match: %s\n", l)
		}
		todo += libTodo
		done += libDone
		same += libSame
		failed += libFailed
		unmatched += len(lost)
	}
	if err := state.Flush(); err != nil {
		return fmt.Errorf("save progress: %w", err)
	}
	if !yes {
		fmt.Fprintf(out, "\n%d images to upload, %d already up to date, %d titles without a match\nplan only; nothing was uploaded\n", todo, same, unmatched)
		return nil
	}
	fmt.Fprintf(out, "\nuploaded %d images, %d already up to date, %d failed, %d titles without a match\n", done, same, failed, unmatched)
	if failed > 0 {
		return fmt.Errorf("%d uploads failed", failed)
	}
	return nil
}
