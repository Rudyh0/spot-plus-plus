# Contributing

## Branches

- `dev` is where development happens. Every push publishes the `:dev` image.
- `main` holds what is released. `dev` is merged into `main` for a release, and the version tag is set on `main`.
- Larger work can go on a feature branch with a pull request into `dev`. The Build workflow runs the tests and builds the image without publishing it.

## Versioning

Spot++ uses [Semantic Versioning](https://semver.org/):

- **MAJOR** for changes that need action from the user (for example a breaking change in the Newznab API or the volume layout).
- **MINOR** for new features.
- **PATCH** for fixes.

Before 1.0.0, a minor version may still contain breaking changes; the CHANGELOG says so.

## Releasing

1. Move the entries under **Unreleased** in `CHANGELOG.md` to a new version heading and commit.
2. Tag and push:

   ```sh
   git tag v0.2.0
   git push origin v0.2.0
   ```

3. The Build workflow publishes `:0.2.0`, `:0.2` and `:latest` and creates the GitHub release.

A tag with a suffix such as `v0.3.0-beta.1` publishes only that tag and creates a pre-release; `:latest` stays on the last stable version.

## Code

- Go: `gofmt`, `go vet` and `go test ./...` must pass.
- Web: `npm run check` must pass.
- All user-facing text goes through the translation files, in Dutch and English.
- Never commit secrets, real Usenet credentials or local data. `.gitignore` covers `data/`, `dev-data/` and `spotpp_master_key`.
