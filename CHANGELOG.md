# Changelog

All notable changes to Spot++ are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.1.0] - 2027-01-02

New films and episodes reach Radarr and Sonarr within minutes of appearing on Spotnet.

### Added

- Offer new spots to Radarr and Sonarr right away (Settings › Radarr & Sonarr, off by default). As soon as a retrieve has stored a new film or episode, Spot++ offers it through the app's `release/push` API. The app decides by its own rules (monitored, quality profile, custom formats, size, delay profile, what it already has) and downloads it itself, so there is no waiting for its RSS sync. The best resolution goes first. The settings page and the spot page show what the app decided and why. Spots wait when an app is down (up to 24 hours) and are offered once. Erotica and spots hidden as spam are never offered.
- Radarr and Sonarr get the NZB through a signed link that works for that one spot only, for 14 days, and contains no API key. The address at which they reach Spot++ is a new setting.
- New spots are also fetched in between the regular retrieves (Settings › Retrieve & connections): every 2 minutes by default, 1 to 10 minutes or off. Only new spots; comments and spam reports follow the regular schedule. After failures the pause doubles, up to 30 minutes.
- A button "Refresh comments" on the spot page fetches the comments placed since the last time, and the page shows when that was. Usenet cannot be asked for the comments of one spot, so this brings those of all spots.

### Changed

- Retrieves never overlap: an update, a check for new spots, fetching comments and a first retrieve run one at a time, and filling in older spots steps aside within one request.
- In an update, the details of new spots are fetched before those of older spots that filling in history left behind.

## [1.0.0] - 2026-12-14

The first release: a Spotnet web client and Newznab indexer in one container, with SABnzbd, NZBGet, Radarr and Sonarr support.

### Security

- Built with Go 1.27; Go 1.24 no longer gets security fixes. Every build now runs `govulncheck`, and a start-up test of the image with the hardened container settings.
- Comments and reports: control characters are removed from every header value (spot title, nickname, newsgroup). Before, a spot title with a hidden line break could add header lines to your comment, such as another newsgroup. Titles, tags, posters, file names and display names are cleaned on input as well.
- Images: at most two are decoded at the same time, and images over 16 megapixels are refused before decoding. Before, a small file could unpack to hundreds of megabytes, many at once.
- Images that live on a website are no longer fetched by default (Settings › Images): fetching them showed that website your server's IP address. Images on Usenet are not affected.
- A stored password or API key belongs to its address: changing the address of the news server, download client, Radarr or Sonarr removes the stored secret, and the test buttons never send a stored secret to another address.
- At most two passwords are checked at the same time, so a burst of logins cannot use gigabytes of memory.
- Failed logins are limited per address (5) and per user name over all addresses (100). Someone else can no longer lock you out with a few wrong passwords.
- Spot website links only work for http(s); values shown in translated texts with markup are escaped; the Newznab API only counts clients with a valid API key.
- The container refuses PUID or PGID 0. The example compose file adds `no-new-privileges`, drops all capabilities except those needed at start-up, and sets memory and process limits. The master key should be `0400`, owned by PUID (the old advice was 0444).

### Changed

- The logo is larger: 36 px in the sidebar, 30 px in the mobile bar, 44 px on the login page.
- The `:dev` image is built from the new `dev` branch; `main` is for releases.

### Fixed

- The spot page only shows "How your Arr stack sees this spot" and the "Also add to Radarr/Sonarr" box when Radarr or Sonarr is linked.

- Times under a minute read "just now" instead of "just now ago".
- Copy buttons (API key, URL, invitation and reset links) did nothing when Spot++ was opened over plain HTTP on the local network, where browsers do not offer the clipboard API. They now fall back to copying a selected text area.
- A download removed in SABnzbd or NZBGet stayed in Spot++ (it was only given up after a week). It now disappears once it is missing from both the queue and the history in two polls in a row; incognito downloads too.
- The "Search in" menu showed oversized check boxes without field names and could fall behind the results: the style of the search field applied to every input in the search bar.
- The overview stayed empty when a download client was set up but nothing was downloading: the server sent `null` instead of an empty list. Every list in the API is now an empty list when there is nothing, and the overview guards against a missing list.
- Listing, counting and filtering spots took up to a minute on a real index (2.3 million spots, 20 GB): the description, image, website and NZB references sat in the middle of every row, so reading a later column (report count, Newznab category, has image) read through all of that text. They now live in a table of their own (`spot_texts`); the spots table holds only the small fields. Migration 2 converts an existing database once at start, after a backup; the full-text index is kept and reads its text through a view.

- The retrieve stopped with "short response" on articles that contain a bare line feed followed by a dot inside a line (spam comments on Spotnet). Only CRLF now ends a line, as RFC 3977 requires.
- "Resume from checkpoint" on a failed first retrieve now keeps the counters and finished phases instead of starting the count at zero.
- After a resume, every phase of the first retrieve shows the whole retrieve (taken from the checkpoints and the database) instead of only the part of the last job.
- The daily backup held the database writer for the whole copy, and seven backups of a large database could fill the disk. A backup now reads on a connection of its own and is written next to the database first, then moved into the backup folder, which may be a NAS share mounted on `/data/backups`. Old backups are removed after the new one is complete (or first, when the backup folder lacks room), and a backup is skipped with a warning in the log when it would not fit.
- Opening a spot and anything else that writes could wait about 20 seconds during a retrieve: SQLite ran its WAL checkpoints on the writing connection right after a commit, and with a WAL of several gigabytes that held the writer. Checkpoints now run on their own connection in the background, the WAL file shrinks back afterwards, and viewed spots are recorded in the background.
- The overview and the menu counts waited up to a minute during a retrieve. The spot counts are now refreshed in the background while the last counts are shown, the count of new spots only looks at recently posted spots, and pages cancel their requests when you leave them.
- Pages could take half a minute to load during a retrieve: the first request after a pause waited for the database writer to record the activity. Activity is now written in the background. The counts for the progress screen no longer read the whole comments table.

### Added

- Comments show Spotnet markup properly: quotes (also nested) with the name of who is quoted, bold, italic, line breaks, web links and `spotnet://` links that open the spot in Spot++. The markup is parsed into plain elements, never inserted as HTML; anything else stays text.

- When a film or series without IMDb or TVDB link gives no single match by name, the download waits and a window shows what Radarr or Sonarr suggests (cover, title, year, a bit of the overview, whether it is already in the library, a link to TMDB or TVDB). You can search further, pick the right one (it is added and the download goes in the app's category) or download without Radarr/Sonarr. `GET /api/v1/arr/search` serves the search. Covers are fetched by Spot++ itself (`GET /api/v1/arr/poster`, only from the TMDB and TVDB image hosts over HTTPS, at most 4 MB), so the browser never contacts those services.
- Icons for categories and types in the sidebar (film, series, book, album, podcast, game controller and so on); a spot without an image shows the icon of its type.

- Radarr and Sonarr link (Settings › Radarr & Sonarr). When you send a film or series to the download client, Spot++ first adds it to Radarr or Sonarr (by its IMDb or TVDB link, with the chosen quality profile and root folder, without starting a search) and sends the download in the category that app watches, so it imports it. Sonarr monitors future episodes by default and always the episode you downloaded. On by default and switchable per download on the spot page and in the download dialog; off in incognito. Erotica is never sent: not the erotica type and no spot with an erotic genre, whatever type it claims. Without an IMDb or TVDB link nothing is added and you get a notice; the download then goes in the usual category. The test reads the quality profiles, root folders and category from the app; API keys are stored encrypted.
- The setup has a step for Radarr and Sonarr (step 8, after the download client). It is optional and can be skipped.
- Spots without an IMDb or TVDB link (most of them) are now looked up in Radarr or Sonarr by name and year, taken from the spot title or release name ("The.Man.with.the.Bag.2026.2160p…" → "The Man with the Bag", 2026). Strict: the name must match exactly (title, original title or alternative title, ignoring case, accents and punctuation) and the year must match, or be one year off when nothing else fits; a film always needs a year. When no film or series or more than one fits, nothing is added and you are told so. The message says when a title was found by name.

- The Spot++ logo (spotlight with `++`) in the app, as favicon and as home-screen icon; it replaces the placeholder logo.
- Repository structure, Go server skeleton with `/healthz` and `/api/version`, Svelte web app placeholder.
- Multi-stage Dockerfile for `linux/amd64` and `linux/arm64` with health check, non-root user (PUID/PGID) and a Docker secret for the master key.
- GitHub Actions workflow: tests on every push and pull request, `:dev` image on `main`, release images and GitHub releases on version tags.
- Design documents and the approved interactive prototype in `docs/design/`.
- Database schema with migrations (backup before each migration), WAL mode, one writer and a pool of readers.
- Encrypted secrets (AES-256-GCM) with the key from the Docker secret `spotpp_master_key`.
- Spotnet support: headers, full spots, comments and reports, RSA verification, spotter IDs, NZB and image decoding, recognition of IMDb/TVDB/TVMaze IDs, release names, seasons and episodes.
- Own NNTP client with TLS, authentication, pipelining and a connection pool, tested against an in-memory news server.
- Users, roles and permissions, Argon2id passwords, sessions with CSRF tokens, API keys (stored hashed, shown once), one-time invitation and reset links, login rate limiting.
- Strict search: every term must occur; short terms match word starts, longer terms also inside words. Title only by default; poster, tag, description, release name and comments can be switched on. Phrases, exclusions, `poster:`, `cat:` and size filters. Spelling suggestion only when there are no results.
- Retrieve engine: first retrieve, scheduled updates and background backfill, with checkpoints in the same transaction as the data, resume after a restart, back-off and fewer connections when the server refuses, and honest progress.
- JSON API for the web app with session cookies, CSRF protection, permission checks and translated error codes; live updates over Server-Sent Events.
- Newznab API (`/api`): caps, search, tvsearch, movie, music, book, details and get, in XML and JSON, with per-key rate limiting.
- SABnzbd and NZBGet with category mapping, rename dialog, incognito downloads and live progress.
- Image cache (Usenet segments or URL, no access to the local network) and NZB cache with a size limit.
- Posting comments and spam reports, signed with a per-user key and hashcash.
- Web app (Svelte 5) following the approved prototype: setup wizard with setup code, first-retrieve progress, overview, spot browser with strict search and selectable search fields, filters, preview, spot pages, downloads, history, favorites, saved searches, settings, users, Arr & API page and help. Dutch and English, desktop, tablet and phone, keyboard shortcuts.
- `spotpp devnntp`: a local test news server with generated test spots.

[Unreleased]: https://github.com/Rudyh0/spot-plus-plus/compare/v1.1.0...HEAD
[1.1.0]: https://github.com/Rudyh0/spot-plus-plus/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/Rudyh0/spot-plus-plus/releases/tag/v1.0.0
