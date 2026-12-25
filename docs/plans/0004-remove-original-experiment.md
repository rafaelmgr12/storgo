# Implementation plan — Remove the original experiment and reuse its configuration

**Status** · Proposed

The repository builds two programs, and only `storgod` is developed. The
original `storgo` demo has its own server, store and encryption helpers, which
`storgod` never imports. Remove the demo. Keep its configuration loader so that
an operator can put node settings in one file instead of repeating flags.

## Review sequence

1. **Plan.** Record the steps, checks and rollback.
2. **Removal.** Delete `cmd/storgo`, `internal/server`, `internal/legacy`,
   `internal/cryptoutil` and `make run`. Move `config/config.go` to
   `internal/config` without changing its contents. The PR passes 300 lines,
   but almost all of them are deletions that only make sense together.
3. **Configuration.** Give `internal/config` the
   settings of [`storgod serve`](../../cmd/storgod/serve.go): `data`, `http`,
   `p2p`, `publish_catalog`, `pull_from` and `pull_id`. Move the environment
   lookups there from `serve`. Add an optional `-config` flag that names a YAML
   file. Return errors instead of panicking. Replace the ports in
   [config.yaml](../../config.yaml.example) with the new keys.

## Configuration contract

**Later change.** `storgod` now reads `config.yaml` from the working directory by
default, and the client commands read their URL from its `api` key. `serve`
accepts only `-config`. The
[configuration guide](../v0.3.md#configuration) describes the current rules.

- Flags override environment variables, which override the file, which
  overrides the defaults.
- The `STORGO_*` names and the defaults stay the same, including loopback
  addresses. An empty variable still counts as unset.
- Without `-config`, no file is read, even if `config.yaml` exists in the
  working directory.
- A missing or malformed file, an unknown key or an invalid value stops
  startup with an error that names the setting or file.
- `STORGO_API_URL` belongs to the client commands and stays where it is.

## Acceptance checks

- After step 2, `make check` and `make lint` pass, no Go file imports a removed
  package and the binary compatibility test passes against `master`.
- After step 3, tests cover each precedence level, a missing file, an unknown
  key and an invalid boolean. An explicit `-publish-catalog` flag still
  overrides an invalid `STORGO_PUBLISH_CATALOG`.
- Both Docker checks pass without changing the Compose files.

## Boundaries and rollback

The wire protocol, stored objects, HTTP API and SQLite schema do not change.
Data written by the original demo was never readable by `storgod`, and no
migration is planned. The original TCP transport in
[pkg/p2p](../../pkg/p2p/tcp_transport.go) is a public API, so its removal needs
its own accepted design document.

Each step can be reverted on its own, starting from the last. After reverting
step 3, replace `-config` with flags or environment variables.
