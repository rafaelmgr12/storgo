# RFC 0009 — Secure pairing

| Field | Value |
| --- | --- |
| Status | Proposed |
| Milestone | `storgod` [v0.7](../ROADMAP.md#v07--secure-pairing) |
| Baseline | [Storgo at d7f41e1](https://github.com/rafaelmgr12/storgo/tree/d7f41e1) |
| Decision requested | Give each node a key, pair two nodes with a single-use invite and serve a folder only to a paired node, over mutual TLS. |

## What changes for the user

Today anyone who reaches the ports can read the synced files, impersonate A or
forge a confirmation. After pairing, only the device you approved can.

1. On A, run `storgod invite`. It prints a code that works once, for 10 minutes.
2. On B, run `storgod pair CODE`. B learns the address and identity of A, and A
   learns the identity of B. Nobody copies node IDs by hand.
3. Run `storgod devices` on either node to see who is paired.
4. Run `storgod revoke DEVICE` on A to end the access of B.

**The code is a secret.** Whoever uses it first becomes the paired device. Send
it through a channel you trust. If someone else used it, B's attempt fails and
A lists a device you do not recognize. Revoke that device.

Revoking stops new transfers. It cannot recall files that B already has.
Pairing needs no account, internet access or third party.

## What is unprotected today

| Path | Problem |
| --- | --- |
| Node ID | [Random and public](../../internal/node/identity.go). A request [claims one](../../internal/node/peer/folder.go) and nothing proves it. |
| Peer port | Plain TCP. `put` accepts objects from anyone, and `get` serves any object whose ID is known. |
| HTTP API | No credentials. The caller also [chooses the peer address](../../internal/httpapi/handler.go), so the node can be made to connect anywhere. |

The loopback defaults hide this until two computers are involved, which is the
case that folder sync exists for.

## Proposed decision

### 1. An explicit paired mode

Add one setting that turns on paired mode. It is off by default, so existing
nodes behave as before. In paired mode the peer port speaks only TLS, inbound
and outbound. **There is no fallback to plain TCP.** A node that cannot
authenticate its peer reports an error and transfers nothing.

The messages inside the connection stay the same. TLS wraps the current
[frames](../../pkg/p2p/frame.go), and new messages are added only for pairing.

### 2. Each node has a key

Create an Ed25519 key in the data directory, readable only by its owner. Both
sides present a self-signed certificate over TLS 1.3 and prove that they hold
the key. Compare the key with the one recorded at pairing. Ignore certificate
names and dates, so a wrong clock cannot break sync.

Keep the current node ID. `folder.db` already refers to it, so receipts and
revisions survive when an existing pair turns on paired mode. Each pairing
binds a node ID to one key. Reject a message whose node ID does not match the
key of its connection.

### 3. A single-use invite

```mermaid
sequenceDiagram
    participant U as User
    participant A as Node A
    participant B as Node B
    U->>A: storgod invite
    A-->>U: Code with address, key fingerprint and secret
    U->>B: storgod pair CODE
    B->>A: Connect over TLS
    B->>B: Check A's key against the code
    B->>A: Node ID and secret
    A->>A: Check the secret, record B's key, discard the invite
    A-->>B: Paired
    B->>B: Record A's key and address
```

The fingerprint lets B recognize A before sending the secret. The secret, 128
random bits, lets A recognize B. A stores only its hash, allows one open invite
at a time and measures the 10 minutes with its own clock.

If the answer is lost, A has paired and B has not. Running `pair` again with the
same code and the same key succeeds until the code expires. Any other key is
rejected.

### 4. A pairing grants one folder

The invite covers the folder that A publishes. A paired B can:

- list the entries of that folder and send receipts for them.
- fetch an object only if some recorded revision of that folder refers to it.

Everything else is refused in paired mode, including `put`, `catalog` and a
`get` for any other object. An unknown device can only try to pair. Check the
pairing on each request, not only when the connection opens.

Folder paths stay in the configuration. Peer IDs and the address of A come from
the pairing. Startup fails if `sync_to_id`, `sync_from`, `sync_from_id`,
`pull_from` or `publish_catalog` is set together with paired mode, so two
sources never disagree about who is trusted.

### 5. Revocation

Remove the key, close open connections of that device and refuse its next
request. B then reports that it is no longer paired, which differs from A being
offline. Pairing again needs a new invite. Received files stay on B.

### 6. The HTTP API needs a token

In paired mode, require a bearer token on every route except `/health` and
`/ready`, and leave the node ID out of an unauthenticated `/health`. Create the
token in the data directory, readable only by its owner. The CLI reads it from
there. A web page open in the browser cannot read that file, so it cannot drive
the API.

Refuse `/replicate`, `/fetch` and `/reconcile` in paired mode. They accept any
address, and no paired device needs them.

HTTP stays unencrypted, so keep it on loopback. Never log the token, the invite
or a key.

## What this does not protect

- A person or program that can read the data directory holds the key and the
  token. Copying that directory clones the device, and **backups now contain
  secrets**.
- Stored objects and synced files are not encrypted at rest.
- An observer still sees which addresses talk, when and how much.
- A paired device can misuse what it was granted. A trusted A can fill B's disk.

This is enough for a hostile local network. Review exposure to the internet
separately, as the roadmap requires.

## Compatibility and rollback

A node in paired mode cannot talk to an older node or to one outside paired
mode. The old node rejects the first TLS byte as an unknown frame version. Turn
the mode on in both nodes. With the mode off, the wire protocol does not change.

To roll back, turn the mode off and restore the `sync_` settings. Older binaries
reject the new key in `config.yaml`, so remove it before starting one. The files,
revisions and receipts stay valid.

## Alternatives and tradeoffs

| Option | Consequence |
| --- | --- |
| Compare fingerprints on both devices | No secret to leak. The user copies or compares two long strings, and people tend to skip the check. |
| Short numeric code with a password-authenticated exchange | Easier to type. It needs a cryptographic protocol that the Go standard library does not offer. The invite can move to it later without changing the stored pairing. |
| Accept the first key seen | No setup step, but an attacker who connects first is trusted. |
| One shared password | Simple. One device cannot be revoked without changing all of them. |
| [go-libp2p](https://pkg.go.dev/github.com/libp2p/go-libp2p/core/host#Host) | Authenticated peers and NAT traversal. It replaces the transport and identity and adds many dependencies, as noted in [RFC 0002](0002-peer-messaging.md#alternatives-and-reasons-to-revisit). |
| Rely on a VPN such as WireGuard | Works today with no code. The user manages another product, and folder access stays open to everyone inside the VPN. |
| Accept TLS and plain TCP on one port | Eases migration, but a fallback can be forced by an attacker. |

**Main cost:** v0.5 catalog replication and manual transfers do not work in
paired mode. They have no folder to limit access to. Add a grant for them only
if someone needs both.

## Acceptance criteria

| Scenario | Required result |
| --- | --- |
| Pair and sync | With no internet access, pair two new nodes and deliver a file. A shows `saved`. |
| Upgrade an existing pair | Turn on paired mode and pair. Confirmed files stay `saved` and no conflict copy appears. |
| Unknown device | A device with another key sends every existing request, with the correct node ID of B. A refuses all of them. |
| Impersonated A | Another key answers at A's address. B sends no secret and no receipt, and changes no file. |
| Invite misuse | An expired, reused or altered code is refused. Repeating with the same key after a lost answer works. |
| Access outside the folder | A paired B asks for an object that is only in A's store, for the catalog and for a `put`. A refuses all three. |
| Revocation | Revoke B during a transfer. The transfer stops, the next request fails after a restart too, and B reports that it is not paired. |
| No plain fallback | A plain TCP request to a paired node gets no data. A paired node never sends one. |
| HTTP | Each protected route without the token, or with a wrong one, returns 401 and has no effect. |
| Secrets | Capture the logs of all scenarios. No invite, token, key, path or address appears. Secret files have mode 0600. |
| Mode off | The [binary compatibility tests](../../cmd/storgod/compatibility_test.go) still pass. |

## Open questions

1. **HTTP outside loopback.** The Docker image listens on `0.0.0.0` inside the
   container. Recommendation: refuse a non-loopback address in paired mode unless
   a second setting allows it, and use that setting only in the image.
2. **Automatic retry after revocation.** Recommendation: B keeps polling at the
   normal interval and shows the error, as it does for other failures.

The technical specification will name the settings, messages, limits and stored
format after this decision is accepted.

## Out of scope

Several folders or devices per node, discovery, NAT traversal, HTTP over TLS,
encryption at rest, key rotation without pairing again, a graphical interface
and custody by a third device.
