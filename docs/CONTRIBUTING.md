
# Contributing to Storgo

Thank you for considering contributing to Storgo, a decentralized, content-addressable file storage system! We appreciate your interest in helping us build a robust and reliable system. Please follow the guidelines outlined below to contribute effectively.

## Getting Started

1. **Fork the Repository**:
   - Navigate to the [Storgo repository](https://github.com/rafaelmgr12/storgo) and click on the "Fork" button to create your own copy of the repository.

2. **Clone Your Fork**:
   - Clone your fork locally by running:

     ```bash
     git clone https://github.com/YOUR_USERNAME/storgo.git
     cd storgo
     ```

3. **Set Upstream Remote**:
   - Add the original repository as the upstream remote to keep your fork up-to-date:

     ```bash
     git remote add upstream https://github.com/rafaelmgr12/storgo.git
     ```

4. **Install Dependencies**:
   - Ensure you have Go installed ([Go installation instructions](https://golang.org/doc/install)).
   - Run the following to install dependencies:

     ```bash
     make deps
     ```

5. **Build and Test**:
   - Build the project:

     ```bash
     make build
     ```

   - Run the tests to verify everything is working correctly:

     ```bash
     make check
     ```

## Contribution Guidelines

### Choosing design documents

Use the smallest set of documents that lets reviewers evaluate the decision,
the implementation and the evidence. Use these defaults for new work.

| Change | RFC | Technical specification | Implementation plan |
| --- | --- | --- | --- |
| New architectural feature | Yes | Yes | Yes |
| Simple feature | — | Optional | Yes |
| Structural refactor | Optional | Yes | Yes |
| Complex bug fix | — | Optional | Yes |
| Significant maintenance or developer workflow change | — | — | Yes |
| Small bug fix | — | — | — |

Use an [RFC](rfcs/) to decide behavior and tradeoffs. A [technical
specification](tech-specs/) describes contracts, ownership and failure
handling. A [plan](plans/) breaks work into reviewable steps with acceptance
checks and rollback instructions. Link existing decisions and put small
implementation details directly in the plan. For example, the
[Compose replication plan](plans/0003-compose-replication.md) reuses RFC 0003.

When a change affects a public contract or data compatibility, review that
decision before implementation even if the proposed patch is small.
Include reproduction steps and test results in the PR, and update affected
guides alongside the change.

### Where to make replication changes

- [Node](../internal/node/node.go) owns startup and shutdown. Its
  [peer](../internal/node/peer/) and [pull](../internal/node/pull/) packages
  remain independent of the parent. The peer reads pages through
  `CatalogReader`. The pull adapter translates peer errors and checks local
  presence for the [manager](../internal/replication/manager.go).
- Keep the manager focused on scheduling and scanning through `Source`
  and `Local`. Put SQL in [catalog](../internal/catalog/), wire handling in
  peer and verified object publication in [store](../internal/store/).
  Follow the [migration and sqlc workflow](commands.md#catalog-migrations-and-sqlc)
  when changing the schema or queries.
- For setup changes, run both [Docker checks](docker.md#automated-test).
  Test [switching Compose modes](docker.md#automatic-replication-with-rest-client)
  with disposable data. Check that uploads stay local until selected.

### 1. Bug Reports and Feature Requests

If you discover a bug or have an idea for a new feature, please [open an issue](https://github.com/rafaelmgr12/storgo/issues) before working on it. This helps avoid duplicate work and gives us a chance to discuss the changes or improvements.

When submitting an issue:

- Clearly describe the problem or feature request.
- Provide steps to reproduce the issue if applicable.
- Suggest a potential solution or describe the feature in detail.

### 2. Pull Requests

1. **Branch from `master`.** Name the branch `type/short-description`, such as
   `feat/p2p-listen` or `docs/peerconn-outbound`.
2. **Make one change in one domain.** See [Scope and size](#scope-and-size).
3. **Run the checks** that apply. Start with `make check`.
4. **Open the PR** with the title and description below.

#### Scope and size

**One PR has one purpose, stays in one domain and becomes one commit.**

A domain is one responsibility, such as storage, the peer protocol, the catalog
or the HTTP API. Scope comes first and size is the warning sign: 150 lines that
change two domains for different reasons are worse than 350 lines about one.
Touching a caller so that the change compiles does not add a domain.

- Aim for up to 200 changed lines, counting additions and deletions.
- Treat 300 as the limit. Above it, split the work or explain in the
  description why it must stay together.
- Do not count generated code, `go.sum` or files that only moved. Move files in
  one PR and change their behavior in another.
- Count tests and keep them with the code they cover. Do not move them to
  another PR to fit the limit.

To split a feature, look for the order in which it can be built: storage, then
protocol, then API, then documentation. If you need "and" to describe the PR,
it is probably two.

#### Titles and commits

Write `type(scope): result` in lowercase, with an imperative verb and no final
period. PRs are squashed, so the title becomes the commit on `master`.

| Type | Use for |
| --- | --- |
| `feat` | New behavior |
| `fix` | A bug fix |
| `refactor` | Structure only, same behavior |
| `test` | Tests only |
| `docs` | Documentation only |
| `chore` | Tooling, build and developer workflow |

The scope is the package or area, such as `node`, `peerconn` or `catalog`.
Omit it if the change has no single area. Name the result, not the activity.

- Good: `feat(peerconn): own bounded inbound TCP streams and listener shutdown`
- Vague: `refactor: improve code`

#### Stacked PRs

Use a stack when one feature needs several PRs that depend on each other.

- Each PR builds and passes its checks without the ones above it.
- Base the first PR on `master` and each of the others on the branch below it.
- Prefix the titles with the position, such as `[2/4]`, and link the PR below in
  the description. Drop the prefix from the squash commit.
- Merge from the bottom up. After changing a lower PR, update those above it.

GitHub supports [stacked pull requests](https://docs.github.com/en/pull-requests/how-tos/stacked-pull-requests)
natively. The `gh stack` extension is optional. It creates the branches and
rebases them for you.

#### During review

Open the PR with one commit. Push fixes as new commits so reviewers can see what
changed since their last read. The squash merge turns them into one commit.
Rewrite a branch under review only to update a stack, and say so in the PR.

#### Description

Follow the [PR template](../.github/pull_request_template.md):

- **Context.** Say why the change is needed. Link the issue, plan or RFC.
- **Changes.** Describe behavior and decisions. The diff already lists files.
- **Verification.** Give the commands you ran, the platform and the results.
  Say what you did not run and why.
- **Limits.** Mention risks, compatibility, rollback and follow-up work, or
  remove the section.

A bug fix includes the steps to reproduce it. A performance claim includes
measurements from before and after.

#### Ready to merge

- It has one purpose, and any size above 300 lines is explained.
- CI passes and review comments are resolved.
- New behavior and fixed bugs have tests.
- Affected guides match the code.
- Protocol, schema and public API changes have an accepted design document.

### 3. Code Style

Please adhere to the following coding standards when contributing:

- Write clear, readable Go code.
- Follow the standard Go formatting with `gofmt`.
- Keep functions small and focused. Split large functions into smaller, reusable units when possible.
- Write comments where necessary to clarify the purpose of complex code.

### 4. Testing

- Ensure your contribution has adequate test coverage.
- Write unit tests for new code or features.
- Make sure tests pass by running `make check`.

## Additional Notes

- **Be Respectful**: Storgo is a community-driven project, and we value constructive feedback. Be respectful in your communication and code reviews.

- **Stay Up-to-Date**: Before starting work on a new feature or bug fix, ensure your branch is up-to-date with the latest changes from the `master` branch:

  ```bash
  git fetch upstream
  git checkout master
  git merge upstream/master
  ```

- **License**: By contributing to Storgo, you agree that your contributions will be licensed under the project's [MIT License](../LICENSE).

---

Thank you again for your interest in contributing to Storgo. We look forward to your contributions!
