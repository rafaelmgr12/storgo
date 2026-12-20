# Storgo technical assessment and restart plan

This is the original planning brief, translated into English. See the
[current roadmap](ROADMAP.md) for implementation status and proposed changes.

## Background and objective

[Storgo](https://github.com/rafaelmgr12/storgo) began in 2024 as an open-source
Go experiment in distributed, content-addressed storage. The goal is to evolve
the prototype incrementally into a reliable distributed object store. Keep
useful behavior while reconsidering architectural decisions where appropriate.

The initial phase calls for a technical assessment and a realistic first
release plan. Review and approve the assessment and proposed architecture
before modifying source code, committing changes or implementing features.

## Assessment scope

### Codebase

Map package responsibilities, dependencies and Go versions. Review storage,
TCP and P2P communication, message serialization, protocol design, cryptography,
concurrency, synchronization, resource management and error handling. Identify
bugs, architectural constraints, unnecessary abstractions and coupling.
Review test coverage and CI. Run the existing suite and race detector where
possible to establish a baseline before proposing changes.

### Storage

Evaluate SHA-256 addressing over object bytes, content deduplication,
immutability, streaming reads and writes, atomic publication, filesystem
layout, integrity checks, crash consistency, durability, concurrent access,
deletion and reference management. Compare refactoring the existing package
with replacing it incrementally.

### Distributed architecture

Trace peer identity and lifecycle, connection management, message framing,
versioning, request correlation, replication strategies, failure detection,
retries, deadlines, backpressure, consistency, network partitions and node
discovery. Require concrete requirements before introducing distributed
consensus or a distributed hash table (DHT).

### Software design

Apply John Ousterhout's *A Philosophy of Software Design*. Evaluate module
depth, interface simplicity, information hiding, cohesion, coupling and
separation of responsibilities. Reduce complexity, avoid premature
abstractions and favor idiomatic Go and the standard library where practical.

## Original development proposal

Revisit the scope and order when technical evidence supports a better approach.

| Milestone | Proposed work |
| --- | --- |
| v0.1 — Local object storage | Content addressing, deduplication, streaming, atomic publication, integrity, concurrent access, persistence, recovery, unit tests and benchmarks |
| v0.2 — Distributed storage | P2P protocol, persistent identities, replication, remote retrieval, failure handling and integration tests |
| v0.3 — Developer experience | HTTP API, CLI, Docker, Compose, configuration and documentation |
| v0.4 — Reliability and observability | Structured logs, Prometheus metrics, health checks, replica reconciliation, fault injection and benchmarks |
| v0.5 — Discovery and scaling | Automatic peer discovery, DHT evaluation, replica placement and chunking |

## Initial exclusions

Defer Kubernetes, microservices, blockchain, token incentives, S3 compatibility,
multiple storage backends, premature optimization and unnecessary external
dependencies.

## Expected assessment deliverables

1. Map the architecture and component responsibilities.
2. Describe existing functionality and verified behavior.
3. Rank technical debt by severity.
4. Document bugs with source references.
5. Illustrate the proposed architecture with diagrams.
6. Explain decisions, alternatives and trade-offs.
7. Specify functional and nonfunctional requirements for v0.1.
8. Plan an incremental migration.
9. Prioritize the engineering backlog with measurable acceptance criteria.
10. Define the testing strategy and the definition of done.

Separate verified findings from assumptions. Preserve repository history and
existing behavior wherever possible. Explain the motivation, manageable scope
and measurable acceptance criteria for each change.
