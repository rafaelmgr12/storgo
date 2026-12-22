# Storgo

![Storgo logo](docs/images/logo.png)

Storgo is an experimental content-addressed object store written in Go.
Store immutable objects by SHA-256 digest and copy them between explicit peers.

**Use a trusted network.** The HTTP and P2P interfaces have no authentication
or TLS. Keep the default loopback addresses for local development.

With Go and GNU Make installed, run `make serve` from the repository root.
In another terminal, run `make ready` and `make put FILE=README.md`.

Try the experimental [Go peer messaging library](docs/peer-messaging.md)
with `go run ./examples/peer-echo`. It prints `hello` and exits.

[Documentation](docs/README.md) · [Roadmap](docs/ROADMAP.md) ·
[Contributing](docs/CONTRIBUTING.md) · [MIT license](LICENSE)
