# Bulk Upload Retail Rate — Go + Web UI

A web service for the retail-rate bulk tariff upload flow against TiDB
Cloud: upload a `.xlsx` file, pick the sequential (v1) or optimized/parallel
(v2) engine, watch live progress, and see the final result with a phase
timeline and duration in the browser.

The two engines are two processing strategies for the same data model, not two different designs:

- **v1 (sequential)** — one row at a time: SELECT to validate, INSERT the
  detail row, repeat. Simple, but every round trip pays full network
  latency, and there's no batching.
- **v2 (optimized)** — preload all master data once, group rows by
  route/district, process groups in parallel with a bounded worker pool,
  and batch each group's detail rows into a single multi-row `INSERT`.

## Prerequisites

- Go 1.22+ (uses `net/http`'s method+path routing)
- A TiDB Cloud cluster reachable from wherever you run this
- A user with `CREATE DATABASE` privilege — setup creates its own database
  (`retail_rate_demo` / `retail_rate_demo_v2` by default) and doesn't touch
  anything else on the cluster

## Setup

```bash
cp .env.example .env   # fill in your TiDB Cloud connection details
go build -o bulkupload-server ./cmd/server
```

## Running

```bash
./bulkupload-server
# listening on http://localhost:8080
```

Open `http://localhost:8080` in a browser. The page has three sections:

1. **Database setup** — pick an engine (v1/v2), set load-test districts per
   city (default 500 → 10,000 CSV-equivalent rows; use 50000 for a
   1,000,000-row test), click **Initialize / reset database**. This creates
   the schema and seeds country/city/product_type/district master data.
2. **Upload & run** — pick the engine, an `.xlsx` file with `city_rate` and/or
   `district_rate` sheets (column headers below), a unique version name, and
   (for v2) a worker count.
3. **Progress & result** — live-updating status badge, row progress meter,
   phase timeline (each phase's duration as a proportional segment, the
   currently-running one pulsing), final counts, total duration, rows/sec,
   and an error table if anything failed validation.

Run history (including runs from previous server restarts) is listed at the
bottom and persisted to `execution_stats_go.jsonl` (one JSON line per run),
so v1 vs v2 runs can be compared after the fact.

### CLI-only setup (no web UI)

For scripting or CI, `-setup` does the same thing as the "Initialize / reset
database" button:

```bash
./bulkupload-server -setup -engine v1 -districts-per-city 500
./bulkupload-server -setup -engine v2 -districts-per-city 500
```

### XLSX file format

Two sheets, matching the original upload template:

**`city_rate`**: `origin, destination, service, product, weight_start, weight_end, rate_type, range_type, publish_rate, shipping_surcharge, doc_surcharge`

**`district_rate`**: `district_code, service, product, weight_start, weight_end, rate_type, range_type, rate_origin, rate_destination`

Header row required; column order doesn't matter (matched by name, not
position).

### Sample files

[`sample_data/`](sample_data/) has three ready-to-upload files, each with
both sheets (`city_rate` fixed at the 8-row demo route; `district_rate`
scaled to the file's row count):

| File | district_rate rows | Required `-setup --districts-per-city` |
|---|---|---|
| `bulk_upload_10000.xlsx` | 10,000 | 500 (the default) |
| `bulk_upload_100000.xlsx` | 100,000 | 5,000 |
| `bulk_upload_1000000.xlsx` | 1,000,000 | 50,000 |

**The districts-per-city value must match the file you intend to upload** —
`district_rate` rows reference district codes (`CGKD0001`, `BDOD50000`, etc.)
that only exist once seeded at that scale; uploading `bulk_upload_1000000.xlsx`
against a database set up with the default 500-per-city will report every
row as an unknown-district error instead of processing it. For example,
before uploading the 1,000,000-row file:

```bash
./bulkupload-server -setup -engine v1 -districts-per-city 50000
./bulkupload-server -setup -engine v2 -districts-per-city 50000
```

To regenerate these files (or make one at a different scale), use
`cmd/genxlsx` — `--districts-per-city` again must match whatever `-setup`
value you plan to seed with:

```bash
go run ./cmd/genxlsx --districts-per-city 500   --out sample_data/bulk_upload_10000.xlsx
go run ./cmd/genxlsx --districts-per-city 5000  --out sample_data/bulk_upload_100000.xlsx
go run ./cmd/genxlsx --districts-per-city 50000 --out sample_data/bulk_upload_1000000.xlsx
```

## API

| Endpoint | Method | Purpose |
|---|---|---|
| `/api/setup/status?engine=v1\|v2` | GET | Is the database set up? Counts. |
| `/api/setup` | POST | `{engine, districts_per_city}` → create schema + seed |
| `/api/upload` | POST | multipart: `engine`, `version_name`, `file`, `workers`, ... → `{job_id}` |
| `/api/jobs` | GET | Run history (this session + archived) |
| `/api/jobs/{id}` | GET | Live status/progress/timeline for one run |

## Design notes

- **Concurrency model**: v2's worker pool is a fixed set of goroutines
  reading from a shared task channel, each with a stable worker ID (needed
  for `job_worker_progress`'s per-worker row) — Go's `database/sql`
  connection pool handles connection reuse across them automatically.
- **v1 relies on autocommit, deliberately**: Go's `database/sql` defaults to
  autocommit (every `Exec` is its own committed statement unless wrapped in
  an explicit `Begin`/`Commit`). That matters because TiDB's pessimistic-lock
  TTL (`performance.max-txn-ttl`, default ~1 hour) aborts any transaction
  that holds locks longer than that — a naive implementation that wraps a
  large sequential run in one long transaction will eventually hit this on
  a big enough file. v1 here never opens an explicit transaction for the
  row loop, so there's no held-lock duration to exceed in the first place.
- **XLSX is parsed via streaming rows** (`excelize`'s `Rows()` iterator), not
  a full in-memory sheet load — a multi-million-row file doesn't need to be
  held in memory all at once just to read it.
- **Single binary, both engines** — engine is a request parameter, not a
  separate deployment; each engine's database name is still kept separate
  (`TIDB_DATABASE` / `TIDB_DATABASE_V2`) so both can be seeded and run
  against the same cluster without colliding.

## Deploying to EC2

If your TiDB Cloud cluster uses a PrivateLink endpoint, it only resolves
from inside that VPC — deploy on an EC2 instance that already has network
access to it (e.g. the same instance used for earlier testing), rather than
trying to reach it from elsewhere.

**1. Get the code onto the instance.** This repo is on GitHub, so just clone it:

```bash
ssh ubuntu@<your-ec2-host>
git clone https://github.com/divaga/bulk-upload-demo.git
cd bulk-upload-demo
```

**2. Install Go, if it isn't already there:**

```bash
uname -m   # confirm architecture (x86_64 or aarch64)
curl -LO https://go.dev/dl/go1.22.6.linux-amd64.tar.gz   # use -arm64 if aarch64
sudo tar -C /usr/local -xzf go1.22.6.linux-amd64.tar.gz
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.bashrc && source ~/.bashrc
go version
```

**3. Build and configure:**

```bash
go build -o bulkupload-server ./cmd/server
cp .env.example .env
nano .env   # fill in real TIDB_HOST / TIDB_USER / TIDB_PASSWORD, etc.
```

**4. Test it runs and connects**, before wiring up anything permanent:

```bash
./bulkupload-server
# Ctrl+C once you've confirmed "listening on http://localhost:8080" and
# the Database setup panel loads without a connection error
```

**5. Run it as a systemd service** — this matters more here than it did for
the old CLI scripts: a plain foreground process (or even `tmux`) still dies
if the instance reboots, and you don't want to babysit an SSH session for a
server that's meant to stay up. `deploy/bulkupload.service` is a ready
template:

```bash
sudo cp deploy/bulkupload.service /etc/systemd/system/
sudo nano /etc/systemd/system/bulkupload.service   # fix User/WorkingDirectory/ExecStart paths if you cloned elsewhere
sudo systemctl daemon-reload
sudo systemctl enable --now bulkupload
sudo systemctl status bulkupload
journalctl -u bulkupload -f   # tail logs
```

Note that an in-progress upload job already survives a dropped SSH session
or closed browser tab on its own — the engine runs in a goroutine inside
the server process, not tied to your HTTP connection, so you can reconnect
later and poll `/api/jobs/{id}` (or check the history table) to see it
finish. systemd is what keeps the *server process itself* alive across
reboots/crashes; it isn't a workaround for a specific job.

**6. Set `AUTH_PASSPHRASE` in `.env`.** Without it, the server logs a startup
warning and runs with no gate at all — anyone who can reach the port can
upload files, and the "Initialize / reset database" button drops and
recreates tables. With it set, every page and API call requires a signed
session cookie obtained by submitting that passphrase at `/login` (see
[Authentication](#authentication) below). This is a single shared secret,
not a hardened multi-user login system — pair it with one of the network
restrictions below, don't rely on it alone:

- **SSH tunnel (recommended, no security group changes):**
  ```bash
  ssh -L 8080:localhost:8080 ubuntu@<your-ec2-host>
  ```
  then open `http://localhost:8080` on your own machine. Nothing needs to
  listen on a public interface at all.
- **Security group rule scoped to your IP only**, if you need to share it
  with a few teammates: allow inbound TCP on `WEB_PORT` (default 8080) from
  your specific IP(s)/CIDR — never `0.0.0.0/0`.

## Authentication

Set `AUTH_PASSPHRASE` in `.env` to require it; leave it unset to run without
auth (a warning is logged on startup either way, so it's obvious from the
logs which mode you're in).

- One shared passphrase, no usernames or per-user accounts.
- On success, the browser gets an `HttpOnly` session cookie, a
  self-verifying `<expiry>.<hmac-sha256>` token signed with a random secret
  generated fresh each time the process starts — so restarting the server
  invalidates every existing session (nothing to clean up, no session
  store to run).
- Passphrase comparison is done over fixed-size SHA-256 digests via
  `crypto/subtle.ConstantTimeCompare`, so it doesn't leak the passphrase's
  length or content through timing.
- Sessions last 24 hours; the header's **Log out** button clears the cookie
  immediately.
- The cookie is not marked `Secure`, since this tool is meant to be reached
  over an SSH tunnel or a locked-down security group on plain HTTP (per
  above). If you put it behind TLS (e.g. an nginx reverse proxy or ALB),
  add `Secure: true` in `internal/webui/auth.go`'s `setCookie`.

## Troubleshooting

**`dial tcp: lookup <host>: no such host`** — DNS can't resolve the host. If
it's a PrivateLink hostname, it only resolves from inside the VPC/network
it's attached to; run this from a machine on that network.

**TLS certificate errors** (`x509: certificate signed by unknown authority`,
similar) — see `.env.example`: point `TIDB_SSL_CA` at a CA bundle that
completes the chain, or set `TIDB_SSL_VERIFY=false` as a last resort (stays
encrypted, skips server-identity verification — only do this over a network
you already trust, like a PrivateLink endpoint).

**`rate_version "..." already exists`** — `rate_version_name` is a unique
key; pass a new `version_name` for each run.
