# Contributing to git-remote-refs

The Rust workspace implements the Git protocol logic. The npm package uses a
wasm-bindgen build, and the Go module in `go/` embeds a separately built
WebAssembly component. Changes to Rust code or dependencies can affect all
three packages. The Go module at the repository root implements the protocol in
Go under `internal/`. Port protocol changes to both implementations.

## Local development

From the repository root, install the tools pinned in [mise.toml](../mise.toml)
and [rust-toolchain.toml](../rust-toolchain.toml), then install the npm dependencies:

```sh
mise install
rustup toolchain install
mise deps
```

| Command                    | Purpose                                                                                                |
| -------------------------- | ------------------------------------------------------------------------------------------------------ |
| `mise run fmt`             | Format the repository before submitting a PR.                                                          |
| `mise run build`           | Build the Wasm bindings and TypeScript output for npm.                                                 |
| `mise run component:build` | Rebuild the component embedded at `go/git-remote-refs.wasm`.                                           |
| `mise run go:generate`     | Rebuild Go bindings and the host contract from [WIT](../bindings/component/wit/world.wit).             |
| `mise run test`            | Build both Wasm targets, type-check TypeScript, run JS and Rust tests, run Go race tests, and lint Go. |

For a shorter feedback loop, use `mise run rstest` for Rust. After building the
npm package, use `mise run jstypes` or `mise run jstest`. For Go, use
`mise run gotest` or `mise run golint`.

## Generated files and CI

`mise run go:generate` uses the prebuilt `wacogo-witgen` binary. Keep its
version in `mise.toml` aligned with `github.com/kjanat/wacogo` in `go/go.mod`.
The same command uses `wasm-tools` to rebuild `go/git-host.wasm` from the
`host` world. The Go runtime reads its import types to check the guest's
exports at load time. It never executes this component.

After changing Rust code, Cargo dependencies, or the WIT interface, run:

```sh
mise run component:build
mise run go:generate
git diff --stat -- go/
```

Review and commit any resulting changes to the embedded Wasm and tracked Go
bindings alongside the source change. Go consumers compile the bytes committed
in the module. CI rebuilds both Wasm targets, regenerates the bindings, and
checks for a clean diff before testing and packaging. On eligible Renovate PRs,
autofix.ci commits a refreshed component when the binary changes.
[CI workflow](workflows/checks.yml) · [Renovate autofix workflow](workflows/autofix.yml)

## Releases

Maintainers release from the `git-remote-refs` Beepboop stream. Cargo, npm, and
both Go modules share a version. Beepboop plans from `master` and owns workflow
dispatch, retries, and signed tags. Use its CLI for releases, including recovery.

Add release notes under `## [Unreleased]` in `CHANGELOG.md`. Beepboop dates
the new section, updates comparison links and prepares a version PR with
both manifests and lockfiles. Each Go module gets its version from its tag.
The component build removes core Wasm debug names because Rust includes
version-dependent hashes in them. A version bump alone should leave the
embedded component unchanged.

For a patch release, CI also loads the preceding stable release's component
from its tag using the candidate Go module's `LoadRuntime`. If this fails
because the WIT interface changed incompatibly, prepare a minor release and
document the migration instead. To check a proposed patch locally (with release
tags available), run:

```sh
mise exec -- bash .github/scripts/check-go-patch.sh 0.7.1
```

Both registries use GitHub Actions OIDC from `release.yml` through the
`crates-io` and `npm` environments. Publishing stops if authentication fails.

1. **Preview the release.** From this checkout, run
   `mise exec -- beepboop release patch --dry-run`. Review the source commit,
   selected packages, and version changes. Use `minor`, `major`, or an explicit
   version in place of `patch` as appropriate.
2. **Start the reviewed release.** Run `mise exec -- beepboop release patch`
   with the same version choice and confirm the preview. If Beepboop opens a
   version PR, review the generated files and CI before merging it.
3. **Check progress.** Run `mise exec -- beepboop runs list`. If a promotion is
   awaiting approval, use
   `mise exec -- beepboop runs publish <run-id> --sourceSha <reviewed-sha>`
   with the commit you reviewed.
4. **Verify publication.** The promotion builds and tests the packages once,
   records the GitHub Actions artifact in Beepboop, and publishes the crate.
   The GitHub release job waits up to 10 minutes for a clean install from
   public npm. It checks the tarball against the tested archive and verifies
   npm signatures and signed provenance. Only then does Beepboop push both signed
   tags from the approved commit. The GitHub release and the root Go module use
   `vX.Y.Z`, and the module in `go/` uses `go/vX.Y.Z`. The `refs/pending/go/`
   refs belong to the previous workflow. The release operation then attaches the
   crate, npm tarball, and component Wasm from the tested artifact and publishes
   the GitHub release. Check the version on crates.io and npm, both Go module
   versions, and the GitHub release assets.

If an operation fails, identify it with `mise exec -- beepboop runs list` and
inspect `mise exec -- beepboop runs recover --help` for recovery options.
A registry upload may have succeeded before a later step failed. Check the
published version before choosing a retry.

[Release configuration](beepboop.json) · [Release workflow](workflows/release.yml)
