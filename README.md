# silo-plugin-common

Shared Go code for Silo admin plugins that bring data in from Plex.

| Package | What it does |
| --- | --- |
| `provision` | Plans and applies Silo libraries and users from a source, matches titles between servers, finds library path rewrites, pairs users for history imports. |
| `provision/plexsource` | Plex client: libraries, users and their tokens, titles, collections, artwork, and the live notification stream. |
| `provision/silotarget` | Silo `/api/v2` client: libraries, users, profiles, home rows, collections, history imports, artwork uploads, temporary per-user keys. |
| `provision/steps` | The operations the plugins run, writing progress to a job: library and user provisioning, home rows, history import, collections, artwork upload and refresh. |
| `kit` | Plugin plumbing on the Silo plugin SDK: admin-only routes, settings kept in Silo's encrypted plugin storage, one job at a time with progress and recent runs, scheduled tasks and events, and the shared page script and styles. |
| `apierr` | Turns HTTP error responses into errors. |

## Use

```sh
go get github.com/poweredbyporkers/silo-plugin-common@latest
```

Plugins need Go 1.26 or newer, which the Silo plugin SDK requires. Build plugins for the Silo server's platform, usually `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`.

To change this module and a plugin together, put both checkouts in a Go workspace:

```sh
go work init ./silo-plugin-common ./silo-plex-artwork-import
```
