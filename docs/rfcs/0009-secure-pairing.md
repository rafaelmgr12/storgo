# RFC 0009 — Secure pairing

| Field | Value |
| --- | --- |
| Status | Accepted in [#176](https://github.com/rafaelmgr12/storgo/pull/176). [#178](https://github.com/rafaelmgr12/storgo/pull/178) ties a pairing to one folder and adds the `Pending` state. |
| Milestone | `storgod` [v0.7](../ROADMAP.md#v07--secure-pairing) |
| Baseline | [Storgo at 654e7ce](https://github.com/rafaelmgr12/storgo/tree/654e7ce) |
| Decision | Give each node a key, pair two nodes with a single-use invite and serve the published files of one folder only to the paired node, over mutual TLS. |

## What changes for the user

Today anyone who reaches the ports can read the synced files, impersonate A or
forge a confirmation. After pairing, only the device you approved can.

1. On A, run `storgod invite`. It prints a code that works once, for 10 minutes.
2. On B, run `storgod pair` and paste the code. Nobody copies node IDs by hand.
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
| Node ID | [Random and public](../../internal/identity/identity.go). A request [claims one](../../internal/node/peer/folder.go) and nothing proves it. |
| Peer port | Plain TCP. `put` accepts objects from anyone. `get` serves any object whose ID is known, old versions included. |
| HTTP API | No credentials. The caller also [chooses the peer address](../../internal/httpapi/handler.go), so the node can be made to connect anywhere. |

## Proposed decision

### 1. An explicit paired mode

One setting turns on paired mode. It is off by default, so existing nodes behave
as before. In paired mode the peer port speaks only TLS 1.3, inbound and
outbound, with **no fallback to plain TCP**. The messages inside stay the same,
and new ones are added only for pairing.

Folder paths stay in the configuration. Peer IDs and the address of A come from
the pairing. Startup fails if `sync_to_id`, `sync_from`, `sync_from_id`,
`pull_from` or `publish_catalog` is also set, so two sources never disagree
about who is trusted.

### 2. Identity is a key

Each node creates an Ed25519 key and presents a self-signed certificate. Peers
compare the key with the one recorded at pairing and ignore certificate names
and dates, so a wrong clock cannot break sync. The node ID remains a label in
the messages. Reject a message whose node ID does not belong to the key of its
connection.

Keep every secret under `credentials/` in the data directory, with mode 0700 for
the directory and 0600 for the files: the key with the node ID, `pairing.db` and
the API token.

**Never replace a missing or unreadable key silently.** Startup fails and names
the recovery command.

### 3. Pairing states

Only A, which publishes the folder, can invite. Two nodes therefore cannot
invite each other at the same time. A folder has at most one paired device.

```mermaid
stateDiagram-v2
    state "A" as A {
        state "Paired" as PairedA
        [*] --> Invited: invite
        Invited --> [*]: expired, replaced or A restarted
        Invited --> Pending: valid code
        Pending --> PairedA: receipts reset
        Pending --> Revoked: revoke
        PairedA --> Revoked: revoke
        Revoked --> Invited: invite
    }
    state "B" as B {
        state "Paired" as PairedB
        [*] --> Joining: pair
        Joining --> [*]: refused or canceled
        Joining --> PairedB: A accepted
        PairedB --> [*]: revoke
    }
```

The code carries A's address, A's key fingerprint and a random 128-bit secret. B
checks the fingerprint before it sends the secret. Each accepted code creates a
random **pairing ID**, which identifies this approval from then on. The approval
covers one key and **one folder ID**. A `Pending` device has no access yet.

| Situation | Behavior |
| --- | --- |
| A second `invite` while one is open | The new code replaces the old one, and the command says so. |
| `invite` while a device is paired | Refused. Revoke that device first, so none is displaced by accident. |
| Two devices use the same code | One transaction accepts the first. The other is refused. |
| Wrong secret | Refused. The invite stays open, so a stranger cannot cancel it. |
| A restarts with an open invite | The invite is lost. It lives only in memory. |
| The computer sleeps or its clock changes | The invite ends when either the wall clock or the elapsed time reaches 10 minutes. |
| A fails before it finishes accepting | The device stays `Pending`. A finishes at the next attempt of B or at startup. |
| An answer arrives for an earlier code | B ignores it. Only the current attempt can change its state. |
| B stops before A answers | B saved the attempt first and repeats it after a restart. |
| A accepted, but the answer was lost | B repeats the request. A recognizes the key and answers "paired", even after 10 minutes. |
| A is unreachable | B stays in `Joining` until A answers or the user cancels. |
| `pair` while B is already paired | Refused. Revoke on B first. |

B deletes the secret when `Joining` ends. Revoking on B only makes B forget A.
Access ends when A revokes.

### 4. Access covers what is published now

A paired B can list the folder, send receipts and fetch an object **only while it
is the current revision of a listed file**. That is the same condition that
[builds the list](../../internal/folder/queries.sql) today. Older revisions and
removed files stay on A's disk, but B can no longer request them. `put`,
`catalog` and any other `get` are refused. An unknown key can only try to pair.

- Check the pairing, its folder ID and the published revision on each request.
- If A's folder ID changes, suspend the access until the user revokes the device
  and invites it again. The old approval never covers another folder.
- Give one answer, `not published`, whether the object is old, removed, outside
  the folder or unknown. It reveals nothing about what A stores.
- A deletion takes effect at the next scan, normally within 30 seconds.
- A transfer that already started may finish.

**This changes B.** A file can change between the list and the download. Today B
[reports a refused download](../../internal/folder/cycle.go) as `blocked` with the
reason `object`. For `not published`, it must record nothing and use the list of
the next cycle. A file that changes faster than B can fetch it may wait until it
settles.

### 5. Receipts belong to one pairing

A shows `saved` only for receipts received under the **current pairing ID**.
A new device, a new key or the same device paired again starts without any.

`folder.db` already [forgets receipts](../../internal/folder/state.go) when the
destination changes. In paired mode, store the pairing ID in that field instead
of the node ID. It has the same format, so the schema does not change.

1. **Revoking cuts access first,** in `pairing.db`. Then A forgets the receipts in
   `folder.db` and `all_saved` becomes false. If A stops between the two steps,
   it finishes the second one at startup, before it accepts requests.
2. **A late receipt is refused.** The transaction that records a receipt also
   compares the pairing ID.
3. **After pairing again,** B sends the outcomes it recorded through the existing
   list of unconfirmed files. Files that did not change are not written again.

Turning on paired mode for an existing pair has the same effect. The files go
back to `waiting` until B confirms them, because nothing proved who sent the
earlier receipts.

### 6. Loss, backup and recovery

Exclude `credentials/` from backups by default. A restored node then asks for a
new pairing instead of trusting old approvals.

| Event | Result | Recovery |
| --- | --- | --- |
| Key lost or damaged, or backup restored without `credentials/` | Startup fails. | Run `storgod reset-identity`, revoke the old device on the other node and pair again. |
| Only A's index lost | The folder gets a new ID. A suspends the device and B shows `not_paired`. | Revoke on both nodes, pair again, then run [`sync-accept`](../v0.6.md#a-lost-its-index) on B. |
| A's key and index lost | Startup fails, as in the first row. | Run `reset-identity` on A, revoke on B, pair again, then run `sync-accept`. Pairing proves who A is, not that its index is the same. |
| B restored with its old key | A still accepts it. B's older index catches up as it does today. | None. |
| B restored with a key that A replaced | A refuses it and B shows `not_paired`. | Pair again. |
| **A restored with old `credentials/`** | **Devices revoked after the backup have access again.** A cannot detect this. | Run `reset-identity` on A before starting it. |
| Device lost or stolen | It keeps the files it received. | Revoke it on the other node. |

`reset-identity` runs with the node stopped. It creates a new key and node ID,
revokes every pairing and forgets receipts. On B it also marks every file for a
new check, so a confirmation under the new identity comes from the folder and
not from an old record. It first finishes an interrupted write, and stops
without changing anything if a local edit could be lost. As with `sync-accept`,
files that you deleted on B come back and local edits become conflicts.

A refused B keeps polling at the normal interval, because A may recover. It
shows `not_paired`, which differs from A being offline.

### 7. HTTP API

In paired mode:

- **Loopback only.** Startup fails if the address that was actually bound is not
  loopback. A separate setting allows another address. The Docker image needs it,
  and its published ports stay on `127.0.0.1`. The setting never waives the token.
- **A token on every route** except `/health` and `/ready`. An unauthenticated
  `/health` omits the node ID. A wrong or missing token returns 401.
- **Regeneration.** `storgod token rotate` replaces the token file atomically.
  The node rejects the old token from the next request, without a restart. Only
  someone with access to the data directory can rotate it, so a leaked token
  cannot lock out the owner.
- **No open destinations.** Refuse `/replicate`, `/fetch` and `/reconcile`, which
  accept any address.

The CLI handles its credentials as follows.

- Read the token from its file. A setting can name another file, but never hold
  the token. There is no flag or environment variable for it, since other
  processes may see them.
- Refuse a token file that other users can read.
- Send the token only to a loopback address or over HTTPS, and never follow a
  redirect. Go's client would [resend it](https://pkg.go.dev/net/http#Client) to
  another port of the same host.
- Read the pairing code from the terminal or standard input, never from an
  argument, which would stay in the shell history.

Never log a token, code, key, path or address.

### 8. No silent return to open mode

Turning on paired mode replaces the content of `node-id` with a marker, after
the key and `pairing.db` are safely stored. The ID moves to `credentials/`.

- **Older binaries do not start.** They reject the marker as an invalid identity,
  even with folder sync off. The v0.5 and v0.6 binaries were tested.
- **A changed configuration does not start.** If the marker exists and the setting
  is missing, startup fails instead of opening a plain port.
- **An interrupted switch is safe.** Before the marker, the node was never paired
  and still works in open mode. Turning the setting on again finishes the switch.

The only way back is `storgod leave-paired-mode`, with the node stopped. It asks
for confirmation, revokes every pairing, deletes `credentials/` and creates a new
node ID. The other node keeps refusing plain connections until its owner does
the same. Then set the `sync_` settings again. Synced files and revisions stay,
and the files return to `waiting`.

Someone who can write to the data directory can still undo all of this.

## Architecture

| Package | Owns | Does not know |
| --- | --- | --- |
| `internal/identity` (new) | Key, node ID, marker and lock | Pairings, network |
| `internal/pairing` (new) | Invites, states, pairing IDs, `pairing.db` and the answer to "is this key paired?" | TLS, messages, files |
| `internal/peerconn` | TLS handshake, deadlines, limits and closing the connections of one key | Why a key is accepted |
| `internal/node/peer` | Messages. Asks through its own interfaces who may call and what is published | How either is stored |
| `internal/folder` | Published revisions and receipts by pairing ID | Keys, devices |
| `internal/httpapi`, `internal/httpclient` | Token check and token use | Pairing rules |
| `internal/node` | Wiring, startup order, the order of each change across databases, reset and leaving paired mode | |

`identity` and `pairing` do not import each other or `node`. `peerconn` receives
the key and reports the key of the peer. `pkg/p2p` stays unauthenticated and
public, so `peer` stops using `p2p.Call` for its own requests.

**Where to store pairings.**

| Option | Consequence |
| --- | --- |
| **`credentials/pairing.db`** (chosen) | Accepting a code and recording the device is one transaction. It uses the existing [runner](../../internal/sqlitedb/migrate.go) on golang-migrate and sqlc. Cost: a third schema history. |
| Tables in `folder.db` | Revocation and receipts would share a transaction. But the guide tells users to [delete that file](../v0.6.md#back-up) to start over, and backups include it. |
| Tables in `catalog.db` | It exists only on a publisher, which paired mode excludes. |
| A JSON file | No schema, but atomic updates, validation and upgrades need new code. |

Two databases cannot commit together, which is why section 5 fixes the order.
The key stays in a file. It is needed before any database and is never updated.

## What this does not protect

- A program running as the same user can read the key and the token.
- While the node is stopped, another local user can listen on its HTTP port and
  receive the token from the CLI. Rotate it if you suspect this.
- Two running copies of one data directory look like the same device.
- Stored objects and synced files are not encrypted. HTTP is not either.
- An observer still sees which addresses talk, when and how much.
- A paired device can misuse what it was granted. A trusted A can fill B's disk.

Review exposure to the internet separately, as the roadmap requires.

## Compatibility

With the mode off, the wire protocol does not change. A paired node cannot talk
to an open or older one, which rejects the first TLS byte as an unknown frame
version. Turn the mode on in both nodes.

**Main cost:** v0.5 catalog replication and manual transfers do not work in
paired mode, because no folder limits their access. Add a grant for them only if
someone needs both.

## Alternatives and tradeoffs

| Option | Consequence |
| --- | --- |
| Compare fingerprints on both devices | No secret to leak, but people tend to skip the comparison. |
| Short numeric code with a password-authenticated exchange | Easier to type. It needs a protocol that the Go standard library does not offer. The code can change later without changing stored pairings. |
| Accept the first key seen | No setup step, but an attacker who connects first is trusted. |
| [go-libp2p](https://pkg.go.dev/github.com/libp2p/go-libp2p/core/host#Host) | Authenticated peers and NAT traversal. It replaces transport and identity, as noted in [RFC 0002](0002-peer-messaging.md#alternatives-and-reasons-to-revisit). |
| A VPN such as WireGuard | Works today with no code. Everyone inside the VPN still has full access. |
| Unix socket instead of a token | No token to leak. The browser interface planned for [v0.9](../ROADMAP.md#v09--desktop-pilot) could not use it. |

## Acceptance criteria

| Scenario | Required result |
| --- | --- |
| Pair and sync | Without internet access, pair two new nodes and deliver a file. A shows `saved`. |
| Existing pair | Turn on paired mode and pair. Files go from `waiting` to `saved` without being written again or creating conflicts. |
| Unknown or impersonated peer | A refuses every request from another key that claims B's node ID. B sends nothing to another key at A's address. |
| Another folder | Replace A's `folder.db`. The paired device reads nothing until it is approved again. |
| Published files only | B asks for an old revision, a removed file, an object outside the folder and a random ID. All four get the same refusal. |
| Edit during a cycle | Change a file after B lists it. B never shows `blocked` for it and gets the new revision later. |
| Concurrent invites | Two invites leave only the last code valid. Two devices racing with one code leave one paired. |
| Interruptions | Kill A and B before and after each commit of the pairing. After a restart the pair completes, or a new code works. No half-paired device has access. |
| Revocation | Revoke during a transfer and during a receipt. The transfer stops, the receipt is refused and `all_saved` is false, also when A is killed between the two steps. |
| Changed identity | Pair a new device, and pair the same one again. No earlier receipt counts. |
| Lost or restored key | Each row of the [recovery table](#6-loss-backup-and-recovery) behaves as described. |
| No silent downgrade | Start a paired node with the v0.5 and v0.6 binaries, without the setting and after an interrupted switch. No plain port opens once the marker exists. |
| HTTP | A non-loopback address fails without its setting. Each protected route returns 401 without the token. After a rotation the old token fails at once. |
| CLI | It refuses a readable token file, a plain remote URL and a redirect. The code never appears in the arguments of a process. |
| Secrets | Capture all logs. No token, code, key, path or address appears. |
| Mode off | The [binary compatibility tests](../../cmd/storgod/compatibility_test.go) still pass. |

The technical specification will name the settings, messages, limits, schema and
lock that keeps the offline commands away from a running node.

## Out of scope

Several folders or devices per node, discovery, NAT traversal, HTTP over TLS,
encryption at rest, deleting old versions from A's disk, a graphical interface
and custody by a third device.
