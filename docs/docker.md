# Test Storgo with Docker Compose

Run the commands from the repository root with Docker, the Compose plugin
and GNU Make. Neither workflow requires Go on the host. The first build
needs access to the Docker base images.

| Goal | Command | What happens to the data |
| --- | --- | --- |
| Try automatic replication | `make up-replication` and [replication.http](replication.http) | Reuses the same local data directories and enables A's catalog and B's pull. |
| Check automatic recovery | `make docker-e2e-replication` | Uses disposable volumes in an isolated project. |
| Check [one-way folder sync](v0.6.md) | `make docker-e2e-folder` | Uses disposable volumes in an isolated project. |
| Check manual transfers | `make docker-e2e` | Uses a separate Compose project and removes its temporary volumes on exit. |
| Explore requests in [VS Code](#vs-code-rest-client) or with [curl](#curl-walkthrough) | `make up` | Keeps both nodes running. `make down` stops them and preserves `.local-data/`. |

Compose stores node data in `.local-data/node-a` and `.local-data/node-b`
under the repository root. Existing data in the former named volumes is not
migrated or removed automatically. The new directories start empty.
Both Make targets create the directories before starting Compose and
run the nodes as your user and group. Run Make as a regular user.
For a rootless daemon that maps container UID 0 to your account, set
`STORGO_COMPOSE_USER=0:0` for these targets. Keep the default host IDs
when using a rootful daemon.

HTTP and P2P have no authentication or TLS. Keep HTTP on loopback and
the P2P ports inside the trusted Compose network.

## Automated test

In addition to Docker and Make, the [test script](../scripts/docker-e2e.sh)
uses Bash, curl 7.71 or later, jq, cmp and either sha256sum or shasum.

```sh
make docker-e2e
```

The test uses dynamically assigned loopback ports, so it can run alongside
the manual setup. All three test scripts use [a Compose override](../compose.e2e.yaml)
to keep test data in disposable volumes outside `.local-data/`.
The manual test waits for readiness and checks both node identities.
It then:

1. Uploads binary data to A, checks the returned SHA-256 and verifies that
   B returns `404` before replication.
2. Pushes the object to B and compares the downloaded bytes with the input.
3. Recreates B with its volume and verifies both the node ID and the bytes.
4. Uploads a different object to B and fetches it into A.
5. Reconciles a third object with an unavailable peer and B. It expects
   `502`, checks that B still received the object and retries with B alone.
6. Checks the HTTP and outbound replication counters on A.

Success ends with `Docker E2E passed`. A failed check reports the step,
prints recent container logs and returns a nonzero exit status. The test
removes its own containers, network, volumes and local Compose images,
not the manual project's resources.

The [automatic test](../scripts/docker-e2e-replication.sh) uses the same
prerequisites and isolation. It selects one of two objects with B offline,
starts B while A is unavailable and restores A. B must receive only the
selected bytes. After unsharing and recreating B, the test checks an empty
scan, persistent identities and retained bytes. Allow time for the real
30-second interval. Each wait for a matching cycle has a 75-second limit.

The [folder test](../scripts/docker-e2e-folder.sh) also uses them. It saves a PDF
on A with B off and restarts A. B must deliver the file before A reports it as
saved. The test then edits the PDF on both nodes and expects both versions. Last,
it makes B's folder read-only, expects `blocked` and restores access.

## Automatic replication with REST Client

Run `make up-replication` from the repository root with Bash, GNU Make
and Docker Compose v2. You can switch from a running `make up` project.
Both commands use the same local data directories. Switching modes may recreate
containers. Finish any active transfers first. **Previously selected objects
become visible again when A resumes publication.**

The [startup script](../scripts/up-replication.sh) applies
[compose.pull.yaml](../compose.pull.yaml), waits for A's local readiness,
reads its persisted `/data/node-id` inside the container and starts B with
that ID and `node-a:7000`. This convenience assumes a trusted local Compose
project. For separate machines, [verify the source ID independently](v0.5.md).

1. Open [replication.http](replication.http) in VS Code with **REST Client**
   by Huachao Mao. Use **Send Request** in order. Adjust the two HTTP URLs
   if you chose custom ports.
2. Upload once. A should return 201. Read the bytes on A and expect 404 on B.
   The file reuses the ID from the named upload. Sending it again generates
   a new payload and changes the ID used by every later step.
3. Send the empty PUT to select the ID on A. A 200 with `{"shared":true}`
   confirms that A saved the selection. Only B can confirm receipt.
4. Retry the GET on B until it returns the same bytes. B scans on startup
   and waits 30 seconds after each cycle. No manual transfer is needed.
   Check `docker compose logs node-b` for [cycle results](v0.5.md#reading-a-pull-cycle).
5. Send DELETE only after B returns 200. B should still serve the copy.
   Removing an ID from the catalog leaves it readable by peers that know it.

**Already uploaded a file?** Keep the local data directories. Use the object
`id` returned by the upload in place of `OBJECT_ID` below. The `node_id`
from `/health` identifies a node, not a file.

```http
PUT http://127.0.0.1:8080/catalog/OBJECT_ID

###
GET http://127.0.0.1:8081/objects/OBJECT_ID
```

| Symptom | Next check |
| --- | --- |
| PUT returns 404 | Read the ID on A first. If the bytes exist, run `make up-replication` in the same project to enable publication. |
| PUT returns 400 | Send a lowercase 64-character object ID and an empty body. |
| B keeps returning 404 | Check B's logs for a completed scan after selection. With no `pull_cycle` events, confirm the project started in pull mode. |
| Startup fails | Inspect `docker compose logs node-a node-b`. Check identity files, data directory permissions, catalog errors and port conflicts. Preserve the data directories. |

Use `make down` to stop either mode and keep data. Use `make up` to return
to manual transfers. The next `make up-replication` reads A's current local
identity and resumes the saved selections. If a data directory was replaced,
check [recovery instructions](v0.5.md#backup-and-restore) before reconnecting.

## Start the manual environment

```sh
make up
make ps
```

| Node | HTTP from your computer | P2P from another container |
| --- | --- | --- |
| A | `http://127.0.0.1:8080` | `node-a:7000` |
| B | `http://127.0.0.1:8081` | `node-b:7000` |

The HTTP client talks to a published host port. The node that receives the
request opens the P2P connection. For example, when asking A to replicate
to B, use `peer=node-b:7000`, not `127.0.0.1:8081`.

If a host port is busy, set `STORGO_NODE_A_PORT` or `STORGO_NODE_B_PORT`
before either startup command, for example `export STORGO_NODE_B_PORT=18081`. Use the
same shell for subsequent Compose commands and update the corresponding
HTTP URL below or in the REST Client file. The P2P addresses stay the same.

## Configuration

`make up` and `make up-replication` copy the root `config.yaml` into the image
used by both nodes, creating it from [the sample](../config.yaml.example) if it
is missing. Edit it and run `make up` again to apply a change. Before running
`docker compose` directly, run `make config.yaml local-data` and export
`STORGO_COMPOSE_USER="$(id -u):$(id -g)"` for the bind mounts.

The image sets `STORGO_DATA_DIR`, `STORGO_HTTP_ADDR` and `STORGO_P2P_ADDR`, so
`data`, `http` and `p2p` from the file apply only outside Docker. A container
must store data under `/data` and listen beyond its own loopback. For a setting
that differs between nodes, use `environment` in the Compose file.

## VS Code REST Client

1. Install the **REST Client** extension by Huachao Mao (`humao.rest-client`).
2. Open [storgo.http](./storgo.http). Click **Send Request** above each
   request in order. If a node is still starting, retry its readiness check.
3. At step 10, run `docker compose restart node-b` in a terminal. Once B
   is ready, compare its identity and replica with the earlier responses.
4. Continue through the fetch, reconciliation and metrics requests.

Each named upload uses a fresh GUID. Later requests read the returned ID
from that response, so you do not need to paste hashes. If a variable is
unresolved, send its named upload first. Resending an upload changes the
object ID; repeat the dependent steps for that new object.

The `404` responses before a copy and the `502` at step 19 are intentional.
Step 20 demonstrates that a partial failure does not roll back successful
copies.

## curl walkthrough

Use one Bash terminal with curl and jq after `make up`. Run each block
in order. The shell variables hold the IDs returned by the API.

### 1. Check both nodes

```bash
A=http://127.0.0.1:${STORGO_NODE_A_PORT:-8080}
B=http://127.0.0.1:${STORGO_NODE_B_PORT:-8081}
run="$(date +%s)-$$"
for node in "$A" "$B"; do
  curl -fsS "$node/health"
  curl -fsS "$node/ready"
done
```

Both nodes should be ready and have different `node_id` values.

### 2. Upload to A, push to B and compare the bytes

```bash
payload="storgo-push-$run"
id=$(curl -fsS --data-binary "$payload" "$A/objects" | jq -er '.id')
echo "$id"
curl -i "$A/objects/$id"
curl -i "$B/objects/$id"  # 404 before replication
curl -fsS -X POST "$A/replicate/$id?peer=node-b:7000"
curl -fsS "$B/objects/$id" | cmp - <(printf '%s' "$payload")
```

`cmp` prints nothing when the bytes match.

### 3. Restart B and check persistence

```bash
docker compose restart node-b
curl -fsS --retry 10 --retry-delay 1 --retry-all-errors "$B/ready"
curl -fsS "$B/health"
curl -fsS "$B/objects/$id" | cmp - <(printf '%s' "$payload")
```

B should report the same `node_id` as before the restart.

### 4. Fetch a different object from B into A

```bash
other=$(curl -fsS --data-binary "storgo-fetch-$run" "$B/objects" | jq -er '.id')
curl -i "$A/objects/$other"  # 404 before fetch
curl -fsS -X POST "$A/fetch/$other?peer=node-b:7000"
curl -i "$A/objects/$other"  # 200 with the bytes uploaded to B
```

### 5. Observe a partial failure, retry and inspect metrics

```bash
third=$(curl -fsS --data-binary "storgo-reconcile-$run" "$A/objects" | jq -er '.id')
curl -i "$B/objects/$third"  # 404
curl -i -H 'Content-Type: application/json' \
  -d '{"peers":["127.0.0.1:1","node-b:7000"]}' "$A/reconcile/$third"
curl -i "$B/objects/$third"  # 200 despite the 502 above
curl -i -H 'Content-Type: application/json' \
  -d '{"peers":["node-b:7000"]}' "$A/reconcile/$third"
curl -fsS "$A/metrics"
curl -fsS "$B/metrics"
```

Port 1 is closed inside A. The first reconciliation returns `502` but
still reaches B. The retry returns `200`. One complete run adds three
successful pushes and one failed push to A's `storgo_replication_attempts_total`.
Fetch does not count as a push. See [replication outcomes](./v0.4-observability.md#replication-outcomes).

## Logs and shutdown

Use `make logs` to follow both nodes and `Ctrl+C` to stop following the
logs. Run `make down` to stop the manual environment. A later `make up`
reuses its data and identities. Do not remove `.local-data/` if you want to
keep them.
