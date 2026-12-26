# Storgo

![Storgo logo](docs/images/logo.png)

Storgo is an experimental content-addressed object store written in Go.
Store immutable objects by SHA-256 digest and copy them between explicit peers.

**Use a trusted network.** The HTTP and P2P interfaces have no authentication
or TLS. Keep the default loopback addresses for local development.

**An upload stays local.** For [automatic replication](docs/v0.5.md),
run `make up-replication` and open [replication.http](docs/replication.http)
in VS Code REST Client. Select an object on A with `PUT /catalog/{id}`.
B fetches missing selections on its next scan. Unsharing leaves existing
copies intact. Peers who know the ID can still read the object.

For the [step-by-step guide](docs/docker.md#automatic-replication-with-rest-client)
use Bash, GNU Make and Docker Compose. Run `make docker-e2e-replication`
to test recovery in an isolated project.

**Sync one folder.** [One-way folder sync](docs/v0.6.md) copies the files of a
folder on A to a folder on B and shows which ones have arrived. It is ready for
a trial with test files.

## Try manual transfers with Docker Compose

With Docker Compose and GNU Make, run `make up` to start two nodes on
`127.0.0.1:8080` and `127.0.0.1:8081` with both automatic roles off.
Open [storgo.http](docs/storgo.http) in VS Code with REST Client, or follow the [curl walkthrough](docs/docker.md#curl-walkthrough).
Run `make down` to stop the nodes and keep their data.

For an automated check, run `make docker-e2e`. It uses a separate Compose
project with temporary volumes and ports. No local Go installation is
required. See the [Docker guide](docs/docker.md) for prerequisites and checks.

## Run locally with Go

With Go and GNU Make installed, run `make serve` from the repository root.
In another terminal, run `make ready` and `make put FILE=README.md`.

Try the experimental [Go peer messaging library](docs/peer-messaging.md)
with `go run ./examples/peer-echo`. It prints `hello` and exits.

[Documentation](docs/README.md) · [Product vision](docs/product/vision.md) ·
[Roadmap](docs/ROADMAP.md) ·
[Contributing](docs/CONTRIBUTING.md) · [MIT license](LICENSE)
