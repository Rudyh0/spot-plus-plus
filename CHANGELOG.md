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
