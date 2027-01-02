<h1 align="center">Spot++</h1>

<p align="center">A modern Spotnet client and Newznab indexer in one container.</p>

---

> **Status: first complete version, not yet released.** All features below are built and tested against a test news server; testing with real Spotnet data is the next step. Try it with the `dev` image.

Spot++ reads Spotnet straight from your own Usenet provider, keeps a fast searchable index and lets you browse, search and download spots from a clean web interface on desktop, tablet and phone. It also works as a Newznab indexer for Sonarr, Radarr, Lidarr and Prowlarr.

## Features

- Spot browser with compact, image-rich results, categories like Spotweb and **strict search**: a result always contains every search term. Search the title only (default) or also the poster, tag, description, release name and comments, and keep that choice as your default.
- Spot pages with description, files from the NZB, comments (read and post, signed with hashcash) and spam reports
- Saved searches with counts of new results, favorites, download and viewing history per user
- Incognito mode that keeps activity out of Spot++'s own history, with a rename dialog for downloads
- SABnzbd and NZBGet integration with category mapping and live download progress
- Offers new films and episodes to Radarr and Sonarr as soon as they appear on Spotnet; those apps decide by their own quality profile and download them (optional)
- Newznab API for the Arr stack (`/api`): caps, search, tvsearch, movie, music, book, details and get, matching on IMDb, TVDB and TVMaze IDs
- Guided first-run setup and a resumable first retrieve with honest progress; scheduled updates and background backfill
- Multiple users with roles and permissions; all settings managed in the web interface
- Dutch and English; desktop, tablet and phone

## Install

One container, one volume and one Docker secret for the encryption key. No `.env` file with passwords: Usenet and download client credentials are stored encrypted in the database.

```sh
openssl rand -base64 32 > spotpp_master_key
docker compose up -d
docker logs spotpp | grep setup_token
```

See [docker-compose.yml](docker-compose.yml) (use the `dev` tag until the first release). Open `http://<host>:8384` and follow the setup wizard. The wizard asks for the **setup code** from the container logs, so nobody else on your network can become administrator first.

Environment variables are only for deployment: `SPOTPP_DATA_DIR` (default `/data`), `SPOTPP_PORT` (default `8384`), `PUID`, `PGID` and `TZ`.

### Trying it without Usenet

The image contains a small test news server with generated test spots:

```sh
docker exec -d spotpp spotpp devnntp -addr 127.0.0.1:1119 -spots 300
```

In the wizard, use server `127.0.0.1`, port `1119`, without TLS and without login.

## Image tags

| Tag | What it is |
| --- | --- |
| `latest` | Latest stable release |
| `1.2.3`, `1.2` | A specific release |
| `dev` | Latest commit on the `dev` branch; may be unstable |
| `sha-<commit>` | One specific commit on the `dev` branch |

Images are built for `linux/amd64` and `linux/arm64` and published to `ghcr.io/rudyh0/spot-plus-plus`.

## Development

Requirements: Go 1.24+ and Node.js 22+.

```sh
cd web && npm ci && npm run build && cd ..
SPOTPP_DATA_DIR=./dev-data go run -tags sqlite_fts5 ./cmd/spotpp
go test -tags sqlite_fts5 ./...
cd web && npm run check
```

During frontend work, run `npm run dev` in `web/` as well; it proxies `/api` to the Go server on port 8384.

See [CONTRIBUTING.md](CONTRIBUTING.md) for versioning and releases.

## Credits

Spot++ builds on the [Spotnet](https://github.com/spotnet/spotnet/wiki) protocol. Thanks to [Spotweb](https://github.com/spotweb/spotweb) and [Spottarr](https://github.com/Spottarr/Spottarr) for their open source work, which served as reference.

## License

[MIT](LICENSE)
