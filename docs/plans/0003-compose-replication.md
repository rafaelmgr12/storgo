# Implementation plan — Try automatic replication with Compose

**Scope** · v0.5 developer experience · [RFC 0003](../rfcs/0003-pull-based-object-replication.md) · [Technical specification](../tech-specs/0003-pull-based-object-replication.md)

A developer who follows the [manual walkthrough](../storgo.http) sees a
successful upload on A and a missing object on B. Both roles are off by
default. Even with both roles enabled, uploading bytes leaves the object
local until someone selects it. Make those two decisions visible and let
the developer observe a real pull without calling a manual transfer route.

## Review sequence

1. **Plan.** Document the change, acceptance checks and contribution guidance.
2. **Compose and REST Client.** Add an opt-in override and a single
   `make up-replication` command. Start A with publication enabled, wait
   for readiness and read its persisted ID inside its container. Validate
   the ID before configuring B with that ID and `node-a:7000`. Use the
   same project, ports and named volumes as `make up`. Give the user a
   separate request file with expected responses and a fresh payload.
3. **End-to-end test.** Add `make docker-e2e-replication`. Exercise the
   same startup path with an isolated project, ephemeral loopback ports,
   bounded waits and cleanup on exit. Reuse the manual test's helpers.
4. **Operator guides.** Connect the entry points, illustrate the cycle,
   document diagnostics and recovery, and align both architecture guides,
   the product scope and roadmap with the pilot.

## Acceptance checks

- Start from empty volumes. Repeat startup with existing volumes and custom
  host ports. Both nodes must keep their IDs and local bytes. A failed
  readiness or identity check must stop setup before configuring B.
- Upload two distinct objects. Select one with an empty PUT. Observe the
  selected bytes on B and a 404 for the unselected object after the scan.
- Keep B running during a source outage. Observe an unavailable cycle and
  local readiness. Restore A with its original ID and selection. Verify
  that B catches up without a manual push, fetch or reconciliation.
- Verify persistence after recreating B, and that unsharing leaves both
  copies intact. Check the next scan no longer lists that selection.
- Return to manual mode with `make up`. Confirm selection routes are
  disabled and stored data remains available. Run both isolated Docker
  checks alongside the manual project and verify cleanup.

## Boundaries and rollback

Use disposable data on a trusted network. The ID comes from the local
Compose project. It cannot authenticate a remote peer. A known ID still
allows object reads after unsharing. Keep existing daemon defaults, wire
messages, SQLite schema, pull timing and CI unchanged. Folder sync and
automatic selection of uploads are outside this change.

To opt out, recreate the services with the base Compose file using
`make up`. Preserve both volumes, including the publisher's catalog.
Enabling the override again resumes polling the saved selections.
