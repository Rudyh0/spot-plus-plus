# Changelog

All notable changes to Spot++ are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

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
