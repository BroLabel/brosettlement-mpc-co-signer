# BroSettlement MPC Co-Signer

[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A customer-hosted co-signing service for 2-of-3 threshold signatures. It creates
primary Share B and recovery Share C during DKG and uses B for normal A+B
signing. After confirmed DKG completion and key activation, C may be retained
outside the Co-Signer in independent customer-controlled storage. Transactions
are signed without reconstructing a complete private key.

The service is built for BroSettlement and uses threshold ECDSA over secp256k1,
implemented with the GG18 protocol through
[`bnb-chain/tss-lib`](https://github.com/bnb-chain/tss-lib). It polls
BroSettlement for signing work, exchanges MPC protocol frames, and publishes
the final result back to the platform.

## How it works

```mermaid
flowchart LR
    Client["Client backend"] -->|"creates transaction intents"| Monolith["BroSettlement API / monolith"]
    Monolith <-->|"Ed25519-authenticated HTTPS<br/>MPC frames and results"| CoSigner["Customer-hosted Co-Signer"]
    Monolith --- A["A · platform share"]
    CoSigner --- B["B · primary share"]
    CoSigner -->|"creates during DKG; export after activation"| C["C · recovery share<br/>Independent customer storage"]
```

The client backend initiates wallet and transaction operations, but it is not
itself an MPC party. The three MPC parties are the BroSettlement platform share
and the two purpose-bound shares created locally by the Co-Signer during DKG:

- **Distributed key generation:** A + B + C participate in GG18 DKG.
- **Normal signing:** A + B form the production 2-of-3 quorum.
- **Recovery quorum:** B + C can sign without A. V1 verifies this path in an
  isolated recovery proof, but does not provide a supported recovery CLI or
  SDK.

While B, C and their decryption material are accessible to the Co-Signer host,
it is a quorum-bearing trust domain. Permanent co-location is not required.
Keep C in an independent trust domain after verifying its external copy; normal
A+B signing does not need C. Treat access during DKG and before separation as
security-critical. Later removal cannot revoke copies already obtained by an
attacker.

TRON signing does not require a blockchain RPC endpoint. Co-Signer checks the
transaction bytes and approved transfer terms locally, but trusts Backend for
the selected TRON network and TAPOS block reference. Mainnet and Nile may
currently share the same derived wallet key/address. A compromised Backend can
therefore present mainnet transaction bytes under a Nile approval when the
approved transfer terms match. See the [TRON network trust boundary](docs/approval-prepared-sign-v2.md#tron-network-trust-boundary)
and the planned derivation-branch separation in
[BROSET-156](https://brolabel.atlassian.net/browse/BROSET-156).

For the wider product and integration model, see the
[BroSettlement documentation](https://www.brolabel.io/en/api-reference/brosettlement)
and the [Co-Signer guide](https://www.brolabel.io/en/api-reference/co-signer).

## Quickstart

Use [Docker Compose](#docker-compose) to run the published image, or
[build from source](#build-from-source) on Linux or macOS.

### Docker Compose

On Windows 11, install [Docker Desktop with WSL 2](https://docs.docker.com/desktop/features/wsl/),
select Linux containers and enable integration for your WSL distribution.
Run the commands below in its Linux terminal, in a private directory under
`~` (outside `/mnt/c` and shared drives). The same files work with Docker
Compose v2 or later on Linux and macOS. Use Windows and macOS for onboarding
and testing. Production operations remain Linux-only.

Save [compose.yaml](compose.yaml) and [.env.example](.env.example) in the same
directory using GitHub's **Download raw file** button. The template pins the
[v2.2.0 image](https://github.com/BroLabel/brosettlement-mpc-co-signer/releases/tag/v2.2.0)
by digest. Confirm backend compatibility before connecting.

**First installation only.** Use a fresh shell without exported `CO_SIGNER_*`
variables, which would override `.env`. Create a private copy of the template.

```bash
umask 077
cp -n .env.example .env
```

Edit `.env` locally.

- Set the API base URL for your environment and supply a dedicated Ed25519
  key with `mpc:raw` scope and its ID.
- Generate the share encryption key once (32 random bytes in standard
  Base64) and keep it and its ID in a secrets manager.
- Choose `external` with an HTTPS endpoint and dedicated bearer token, or
  explicitly select `auto_approve` to approve transfers automatically.
  See [approval operations](docs/approval-operations.md) before choosing.

Restrict Docker access to trusted operators. Container inspection and
unredacted Compose output can reveal credentials. Never share or commit `.env`.

Use one dedicated volume per installation. Check that the name is unused
before creating it. If you choose a different name, set `CO_SIGNER_VOLUME`
in `.env` to match.

```bash
docker volume ls
docker volume create cosigner-data
```

**Start and verify.** Run only one Co-Signer per organization.

```bash
docker compose config --quiet
docker compose up -d
curl -sS http://127.0.0.1:8081/health
```

Allow time for startup. Check `processReady` and `signingReady`, and wait
for `provisioningReady` before creating a key. Confirm the organization
shows the Co-Signer as online. Use `docker compose stop` to stop it.

**Updates and recovery.** Keep the same `.env` and external volume.
The volume holds both share directories and the approval journal under
`/var/lib/co-signer`. If it goes missing, stop and follow the
[restore procedure](docs/approval-operations.md#recovery-and-restore).
Never create an empty replacement. Before updating, follow the
[release instructions](docs/release-channels.md), stop the old instance,
set `image` in `compose.yaml` to the approved release digest, then run
`docker compose pull` and repeat the start and verification steps.

## Build from source

### Prerequisites

- Go 1.24 or newer
- OpenSSL for the example share-encryption key command
- A BroSettlement environment and an Ed25519 API key with the `mpc:raw` scope

The public API reference currently documents the staging base URL. Use the URL
and credentials issued for your environment in production. See
[API authentication](https://www.brolabel.io/en/api-reference/authentication)
for the Ed25519 key and request-signing contract.

### Choose a release and build

Production installations use the latest **stable release**. Staging previews
must be selected explicitly; neither a branch checkout nor the `staging` image
is a production release. See [release channels](docs/release-channels.md).

Install and authenticate the GitHub CLI (`gh`) with repository access, then
resolve the stable version once and check out that exact tag:

```bash
COSIGNER_VERSION=$(gh release view --repo BroLabel/brosettlement-mpc-co-signer --json tagName --jq '.tagName')
git clone --branch "$COSIGNER_VERSION" --depth 1 https://github.com/BroLabel/brosettlement-mpc-co-signer.git
cd brosettlement-mpc-co-signer

GOWORK=off go mod download
mkdir -p bin
GOWORK=off go build -trimpath \
  -ldflags="-X main.version=${COSIGNER_VERSION#v} -X main.revision=$(git rev-parse HEAD)" \
  -o ./bin/co-signer ./cmd/co-signer
```

For staging, replace the first command with an explicitly approved preview tag
(for the current staging backend, `COSIGNER_VERSION=v2.1.0`). Future previews use
`vX.Y.Z-rc.N`. Match the API URL and credentials below to the selected environment.
The [Latest release](https://github.com/BroLabel/brosettlement-mpc-co-signer/releases/latest)
is reserved for the production-compatible version.

Containers follow the same selection: pull
`ghcr.io/brolabel/brosettlement-mpc-co-signer:$COSIGNER_VERSION` and pin its digest
in deployment configuration. `latest` tracks stable releases; `staging` tracks
staging development. Publishing a release does not update an installed client.

### Configure

Create two separate private artifact directories on the same persistent volume
for local DKG publication. This is not a requirement to retain C files there
permanently after key activation:

```bash
install -d -m 0700 "$PWD/.local/co-signer/primary"
install -d -m 0700 "$PWD/.local/co-signer/recovery"
```

The configuration below targets production. For an explicitly selected staging
preview, set `CO_SIGNER_MONOLITH_URL` to
`https://brosettlement-staging-api.brolabel.io` and use staging credentials.

Set the required environment variables. Generate
`CO_SIGNER_SHARE_ENCRYPTION_KEY` once, store it in a secrets manager, and keep
the same value and key ID for the lifetime of every encrypted artifact.

```bash
export CO_SIGNER_MONOLITH_URL="https://brosettlement-api.brolabel.io"
export CO_SIGNER_API_KEY_ID="<api-key-id>"
export CO_SIGNER_API_PRIVATE_KEY="<Ed25519 PKCS#8 PEM, hex, or Base64 private key>"

export CO_SIGNER_PRIMARY_SHARES_DIR="$PWD/.local/co-signer/primary"
export CO_SIGNER_RECOVERY_SHARES_DIR="$PWD/.local/co-signer/recovery"
export CO_SIGNER_SHARE_ENCRYPTION_KEY="$(openssl rand -base64 32)"
export CO_SIGNER_SHARE_ENCRYPTION_KEY_ID="local-dev-v1"
```

On first startup, the service creates `approval` beside the primary directory,
with a private initialization marker inside primary and a matching identity in
the journal. Keep their common parent on persistent storage. No approval env is
required. After initialization, a lost or empty replacement journal stops startup.

The service also loads a local `.env` file. Never commit `.env`, API private
keys, share-encryption keys, or generated share artifacts.

### Run

```bash
./bin/co-signer
```

The health and Prometheus metrics endpoints listen on port `8081` by default:

```bash
curl -i http://127.0.0.1:8081/health
curl -sS http://127.0.0.1:8081/metrics
```

`/health` can return `503 Service Unavailable` while startup reconciliation or
DKG pre-parameter preparation is still in progress. Its JSON response reports
process, signing, and provisioning readiness separately.

## Runtime model

Once started, the Co-Signer:

1. polls the BroSettlement monolith for organization-scoped DKG and signing
   intents;
2. claims work with Ed25519-authenticated HTTP requests;
3. runs the local primary and recovery parties and exchanges MPC frames through
   the monolith relay;
4. persists encrypted, immutable key-share artifacts after DKG;
5. publishes completed, failed, or timed-out MPC results back to the monolith.

Run exactly one active Co-Signer installation per organization. Two
installations using the same organization credentials can claim or replay the
same work and cause a self-inflicted availability failure. During upgrades,
stop the old process before starting the new one.

### DKG readiness and time bounds

After a claim, the Co-Signer polls until the monolith reports the exact
authoritative `RUNNING` lifecycle before starting either local DKG party. Time
spent queued in `PENDING` is therefore not MPC protocol idle time. Once the
session is `RUNNING`, the signer watchdog measures missing MPC progress, while
the immutable DKG session deadline remains the overall limit. A longer watchdog
setting can accommodate normal startup and relay latency; it does not guarantee
DKG completion under unlimited queueing or load.

## Configuration

### Required variables

| Variable | Description |
| --- | --- |
| `CO_SIGNER_MONOLITH_URL` | BroSettlement base URL, without a trailing `/api/v1` path. |
| `CO_SIGNER_API_KEY_ID` | ID of an Ed25519 API key authorized for Co-Signer operations. |
| `CO_SIGNER_API_PRIVATE_KEY` | Ed25519 private key as PKCS#8 PEM, 32- or 64-byte hex, or standard Base64. |
| `CO_SIGNER_PRIMARY_SHARES_DIR` | Absolute, pre-existing private directory for primary B artifacts. |
| `CO_SIGNER_RECOVERY_SHARES_DIR` | Absolute, pre-existing private destination for C publication during DKG; it must not equal or overlap primary. Activated keys' C files may be retained externally. |
| `CO_SIGNER_SHARE_ENCRYPTION_KEY` | Canonical padded standard Base64 encoding of exactly 32 random bytes. |
| `CO_SIGNER_SHARE_ENCRYPTION_KEY_ID` | Stable printable ASCII identifier, 1–255 bytes, for the encryption-key reference. |

### Optional variables

| Variable | Default | Description |
| --- | --- | --- |
| `CO_SIGNER_HTTP_ADDR` | `0.0.0.0:8081` | Health and metrics listen address. If unset, `PORT` is honored. |
| `CO_SIGNER_MAX_CONCURRENT` | `4` | Maximum number of concurrent MPC jobs. |
| `CO_SIGNER_POLL_MIN_INTERVAL` | `2s` | Minimum actionable-intent polling interval. |
| `CO_SIGNER_POLL_MAX_INTERVAL` | `10s` | Maximum polling interval after backoff. |
| `CO_SIGNER_POLL_BACKOFF_FACTOR` | `1.5` | Polling backoff multiplier. |
| `CO_SIGNER_FRAME_POLL_INTERVAL` | `500ms` | Interval used to poll for inbound MPC frames. |
| `CO_SIGNER_HTTP_TIMEOUT` | `30s` | Timeout for BroSettlement HTTP requests. |
| `CO_SIGNER_PREPARAMS_GENERATION_PARALLELISM` | `2` | Number of GG18 pre-parameter generation workers. |

The process lifetime lock is always stored at
`<CO_SIGNER_PRIMARY_SHARES_DIR>/.co-signer.lock`; it is not independently
configurable. Legacy `CO_SIGNER_PARTY_ID`, `CO_SIGNER_SHARES_DIR`,
`CO_SIGNER_SHARE_ENCRYPTION_KEY_REF`, `CO_SIGNER_STATE_DIR`, and
`CO_SIGNER_LOCK_PATH` settings are unsupported and cause startup validation to
fail.

## Artifact custody and recovery

The primary and recovery stores use one in-memory AES-256 key provider and the
same stable key reference. The raw encryption key is never returned by store
configuration or written to logs. Preserve the original key and its reference
for the lifetime of every artifact; v1 has no passphrase hashing, key rotation,
re-encryption, or old-key lookup. Preserve B and C in independently controlled
backup locations, with the encryption key protected separately.

After confirmed DKG completion and key activation, the customer may transfer
the unchanged C artifact to independent storage outside the Co-Signer,
including offline storage. Verify exact bytes, key identity and recoverability
with the original encryption key and key reference before removing the local
copy. Preserve the original filename and never destroy the last recoverable
copy. The service does not perform this custody transfer automatically.

Keep the configured local recovery directory available for future DKG; an
empty directory does not imply that existing keys lack externally held C
artifacts. Preserve primary B, the primary initialization marker and the
approval journal across restarts and upgrades. Separating C is not permission
to remove the volume, journal or other share artifacts. See the
[post-activation custody procedure](docs/runbooks/recovery-artifact.md#post-activation-share-c-custody).

Immutable artifact publication is supported on Linux and macOS. Production
operations remain Linux-only; macOS support is intended for local development
and verification.

Read the following before operating the service:

- [Artifact format v1](docs/artifact-format-v1.md)
- [Recovery artifact runbook](docs/runbooks/recovery-artifact.md)
- [Security policy](SECURITY.md)

## Client API request signing

The Co-Signer authenticates monolith HTTP requests with Ed25519 signatures. The
canonical request contains exactly six newline-separated lines:

```text
METHOD
EXACT_REQUEST_TARGET
BODY_HASH
TIMESTAMP
NONCE
API_KEY_ID
```

- `METHOD` is the uppercase HTTP method.
- `EXACT_REQUEST_TARGET` is the value of `req.URL.RequestURI()` after the URL is
  fully constructed. Query parameter order, repeated and empty values, and
  percent encoding are preserved exactly.
- `BODY_HASH` is the lowercase hexadecimal SHA-256 digest of the exact request
  body bytes. It is an empty line for requests without a body.
- `TIMESTAMP`, `NONCE`, and `API_KEY_ID` match the corresponding API-signing
  headers and configured key ID.

`X-Api-Body-Hash` is sent only when a body is present.
`X-Idempotency-Key` is not part of the canonical request. Each retry constructs
and signs a new request with a fresh timestamp and nonce.

## Development

Run the regular test and contract suites with workspace discovery disabled:

```bash
GOWORK=off go test ./...
GOWORK=off go run ./cmd/mpc-contracts verify
```

The full Linux-only verification includes race tests, filesystem crash
evidence, fuzzing, an isolated B+C recovery proof, and a production build:

```bash
make verify-mpc-2of3
```

Contributions are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) and
report sensitive findings according to [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License 2.0](LICENSE).

## Network compatibility and MPC Core

Co-Signer owns transaction intent validation, including the chain, sender,
recipient, amount and digest. Protocol rules and golden vectors live here rather
than in Core. Core accepts the verified digest and an opaque chain/context
binding; it does not encode addresses or register networks. The existing v1
context commitment is unchanged.

DKG completion uses persisted share evidence and public keys. Core no longer
returns a network address or reports `ErrMissingDKGAddress`. Upgrades preserve
existing key shares and do not require another DKG. Signer and Co-Signer must pin
the same reviewed Core revision, without local module replacements in builds.

### Durable transfer approvals

Approval dispatch is enabled by default. `CO_SIGNER_APPROVAL_MODE` defaults to `auto_approve`; set `external` explicitly to require organization approval. Without `CO_SIGNER_APPROVAL_JOURNAL_DIR`, the journal defaults to `approval` beside the primary share directory and is created with `0700` permissions on first initialization. Its parent must be writable by the service user, owned by that user, and on the same filesystem as primary shares; mount their common parent on persistent storage. An explicit journal path remains supported and must already exist. Standard `0755` and `0750` directory permissions are accepted; group/other write access is rejected, and journal files remain `0600`. External mode also requires the exact HTTPS `CO_SIGNER_APPROVAL_ENDPOINT` and dedicated `CO_SIGNER_APPROVAL_BEARER_TOKEN`; invalid configuration or API failures never fall back to auto mode. Backend derives the organization from the API key. Co-Signer uses each validated authorization's `orgId` for its journal, organization API request and signed decision, without a separate startup lookup. No organization ID or configuration revision variable is required. The journal pins each request's mode/endpoint and exact signed decision; saved receipts retry independently of backend pending discovery. Automatic mode uses the same durable path and makes no organization calls. The worker is independent of SIGN permits. Deployments must use separate API signing keys.

Read [approval operations](docs/approval-operations.md) before provisioning storage, changing modes or restoring history. A missing existing journal is an integrity/recovery event, never a reason to create an empty replacement. Backend and Co-Signer require a coordinated mandatory-approval cutover.
