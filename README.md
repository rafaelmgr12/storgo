# Storgo

![Storgo logo](docs/images/logo.png)

Storgo is an experimental content-addressed object store written in Go.
Store immutable objects by SHA-256 digest and copy them between explicit peers.

**Use a trusted network.** The HTTP and P2P interfaces have no authentication
or TLS. Keep the default loopback addresses for local development.

Try [automatic replication](docs/v0.5.md) to select objects on one node
and let a second node catch up after an outage. Both roles default to off.

## Try it with Docker Compose

With Docker Compose and GNU Make, run `make up` to start two nodes on
`127.0.0.1:8080` and `127.0.0.1:8081`. Open [storgo.http](docs/storgo.http)
in VS Code with REST Client, or follow the [curl walkthrough](docs/docker.md#curl-walkthrough).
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
