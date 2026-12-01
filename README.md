<h1 align="center">Spot++</h1>

<p align="center">A modern Spotnet client and Newznab indexer in one container.</p>

---

> **Status: in development.** The repository, build pipeline and container are in place. The application itself is being built in phases; see [docs/design](docs/design/).

Spot++ reads Spotnet straight from your own Usenet provider, keeps a fast searchable index and lets you browse, search and download spots from a clean web interface on desktop, tablet and phone. It also works as a Newznab indexer for Sonarr, Radarr, Lidarr and Prowlarr.

## Planned features

- Spot browser with compact, image-rich results, categories like Spotweb and strict search: a result always contains every search term
- Saved searches, favorites, download and viewing history per user
- Incognito mode that keeps activity out of Spot++'s own history
- SABnzbd and NZBGet integration with live download progress
- Newznab API for the Arr stack, matching on IMDb and TVDB IDs
- Guided first-run setup and a resumable first retrieve with honest progress
- Multiple users with roles; all settings managed in the web interface
- Dutch and English

## Install (once released)

One container, one volume and one Docker secret for the encryption key. No `.env` file with passwords: Usenet and download client credentials are stored encrypted in the database.

```sh
openssl rand -base64 32 > spotpp_master_key
docker compose up -d
```

See [docker-compose.yml](docker-compose.yml). Then open `http://<host>:8384` and follow the setup wizard.

## Image tags

| Tag | What it is |
| --- | --- |
| `latest` | Latest stable release |
| `1.2.3`, `1.2` | A specific release |
| `dev` | Latest commit on `main`; may be unstable |
| `sha-<commit>` | One specific commit on `main` |

Images are built for `linux/amd64` and `linux/arm64` and published to `ghcr.io/rudyh0/spot-plus-plus`.

## Development

Requirements: Go 1.24+ and Node.js 22+.

```sh
cd web && npm ci && npm run build && cd ..
SPOTPP_DATA_DIR=./dev-data go run ./cmd/spotpp
```

During frontend work, run `npm run dev` in `web/` as well; it proxies `/api` to the Go server on port 8384.

See [CONTRIBUTING.md](CONTRIBUTING.md) for versioning and releases.

## Credits

Spot++ builds on the [Spotnet](https://github.com/spotnet/spotnet/wiki) protocol. Thanks to [Spotweb](https://github.com/spotweb/spotweb) and [Spottarr](https://github.com/Spottarr/Spottarr) for their open source work, which served as reference.

## License

[MIT](LICENSE)
