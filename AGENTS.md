# Storgo agent guide

Storgo is an experimental content-addressed object store in Go. Nodes store
immutable objects by SHA-256 and copy them between explicit peers.

## Commands

| Task | Command |
| --- | --- |
| List all targets | `make help` |
| Test one package | `go test -race ./internal/store` |
| Full check before a PR | `make check` |
| Lint and vulnerability checks | `make lint` and `make vuln` |
| Check generated catalog code | `make sqlc-check` |
| Docker checks | `make docker-e2e`, `make docker-e2e-replication` and `make docker-e2e-folder` |
| Check this agent setup | `make agents-check` |

## Where code goes

| Package | Owns |
| --- | --- |
| `cmd/storgod` | Daemon and CLI. New features start here. |
| `internal/node` | Startup, shutdown and wiring |
| `internal/identity` | Node ID, key and paired mode marker on disk |
| `internal/pairing` | Paired devices: `pairing.db`, states, codes and invites |
| `internal/node/peer` | Object protocol and wire messages |
| `internal/node/pull` | Adapter between the peer protocol and the manager |
| `internal/replication` | Scan scheduling through `Source` and `Local` |
| `internal/catalog` | Shared selections, SQL and migrations |
| `internal/sqlitedb` | Opening and migrating private SQLite files |
| `internal/folder` | One-way folder sync: state, scanning, saving and recovery |
| `internal/config` | Settings of `storgod` from `config.yaml` and the environment |
| `internal/store` | Object integrity and publication on disk |
| `internal/peerconn` | TCP and TLS connection lifetimes, deadlines and limits |
| `internal/httpapi` | HTTP routes, token check, logs and metrics |
| `internal/apitoken` | Private file with the HTTP API token |
| `internal/privatefile` | Reading and replacing files that hold secrets |
| `pkg/p2p` | Public experimental messaging API |

`peer` and `pull` must not import `internal/node`.

`NewTCPTransport` and its related types in `pkg/p2p` belong to the original
experiment, which was removed. Do not extend them or reuse them in `storgod`.

## Rules that must hold

- Publish an object only after its digest matches. Never replace an existing
  object, even a corrupt one.
- Uploads stay local. Only an explicit selection adds an object to the catalog.
- Unsharing never deletes bytes.
- Node IDs identify peers but do not authenticate them. HTTP and P2P have no
  authentication or TLS, so keep default addresses on loopback.
- Do not log object IDs, query strings or peer addresses in HTTP request logs.
- Keep the wire protocol compatible with older nodes unless an accepted RFC
  says otherwise.
- Never edit `internal/catalog/catalogdb`, `internal/folder/folderdb` or
  `internal/pairing/pairingdb` by hand or change an existing migration.

## Working here

- Read [docs/CONTRIBUTING.md](docs/CONTRIBUTING.md) before a structural change.
  It says when an RFC, technical specification or plan is needed.
- Before writing or reviewing Go, read [docs/go-style.md](docs/go-style.md).
- Match the surrounding code. Do not reformat or refactor what the task does
  not touch.
- One PR has one purpose, one domain and one commit. Aim for 200 changed lines
  and stop at 300. Plan larger work as stacked PRs before writing code.
- Commit, push or open a PR only when the user asks. Never push to `master`,
  merge or force-push without explicit permission.
- Update the affected guide in `docs/` with the code. Link to existing
  documents instead of repeating them.
- Report checks you could not run. Never describe them as passing.

## Skills

Step-by-step procedures live in `.agents/skills/`. If your tool does not load
them automatically, open the matching file:

- [write-go](.agents/skills/write-go/SKILL.md): write or change Go code and its
  tests.
- [verify-change](.agents/skills/verify-change/SKILL.md): choose and run checks
  after an edit.
- [review-change](.agents/skills/review-change/SKILL.md): review a diff or PR
  for bugs and broken project rules.
- [open-pr](.agents/skills/open-pr/SKILL.md): name the branch, write the commit
  and open a PR.
- [catalog-migration](.agents/skills/catalog-migration/SKILL.md): change the
  SQLite schema or queries.
- [design-doc](.agents/skills/design-doc/SKILL.md): decide on and write an RFC,
  specification or plan.

`.claude/skills/` contains only links to those folders. To add a skill, create
`.agents/skills/<name>/SKILL.md`, link it with
`ln -s ../../.agents/skills/<name> .claude/skills/<name>`, list it above and
run `make agents-check`.
