# Operations contracts

Stable identifiers are retained for code and regression-test references. Feature guides provide operational detail.

V1: `admin` and `postgres` share a Compose network.

V17: Critical image vulnerabilities fail the build workflow.

V20: Proxy runs unprivileged without restoring UID/GID capabilities.

V26: Rolling/monthly R2 keys unique + immutable; first monthly snapshot idempotent; runtime never deletes.

V27: Missing config, base backup, archive, encrypt, signature, upload, or verification error fails job, pings failure, and cleans temporary data.

V28: Physical restore materializes the complete cluster only into an empty target directory unless an explicit target-scoped override is supplied.

V29: Weekly isolated verifier authenticates + decrypts a snapshot, verifies the PostgreSQL backup manifest, boots the restored whole cluster, checks both databases/schemas/data/FKs, and uses read-only R2 credentials.

V30: R2 rolling lock/lifecycle = 30d/31d; monthly = 366d/370d; incomplete multipart = 1d.

V31: Persistent systemd timer runs at 00:15 and 12:15 UTC, prevents overlap and bounds a run to 1h. Backup health uses an eighteen-hour freshness window; see [backup and recovery](backup-recovery.md).

V32: Backup rclone remote config works inside the read-only non-root backup image without relying on a writable home config.

V33: Backup state/output mounts are made writable before backupctl drops to UID 1000.

V34: Core-owned teacher routes (`devices`, `blocks`, `alerts`, `maintenance`) proxy to Core; all other `/api/teacher/*` routes proxy to Admin.

V38: Proxy container health uses an internal HTTP endpoint that does not redirect or require public TLS validation.

V53: Replacement-host recovery mounts the age identity at the path required by `backupctl restore`.

V56: Tagged releases complete repository verification before signing, image publication, GitHub Release publication, or deployment.

V61: Backup snapshot selection matches exact snapshot identifiers, never substrings.

V62: Backup freshness rejects success markers dated in the future.

V65: CI invokes Trivy through an immutable release commit.

V70: Every encrypted backup object has a detached Ed25519 signature verified before age decryption; the signing private key exists only in production while verifier/recovery use only its public key.

V71: Backup and restore operate on the whole PostgreSQL 16 cluster as one consistent physical unit, never as sequential per-database logical dumps.

V72: Restore accepts a signed snapshot only when its manifest snapshot ID and creation month match the immutable R2 object key selected for download.

V74: The production backup container starts directly as UID/GID 1000 with all capabilities dropped and does not depend on privileged startup ownership changes.

V75: The proxy runs as UID/GID 101 with all capabilities dropped and receives only validated matching TLS certificate/key copies through a read-only private volume; it never mounts the host Let's Encrypt tree.

V76: Certificate renewal recreates `cert-init` with the persisted active release image tag and fails closed when that tag is unavailable; it never falls back to `latest`.

V77: Backup integration binds the MinIO console to a deterministic port distinct from the S3 API port.

V78: Docker build contexts exclude host dependency and build-output directories so images use only dependencies installed inside their build stages.

V80: Proxy CI admits only the downloaded `dashboard/dist` build artifact from otherwise excluded host build outputs and scans the same rootless runtime shape as production.

V81: The development gateway exposes the production route-ownership contract at host port 8000 without TLS or production certificate dependencies.

V87: The default Day 2 Compose graph contains only its eight demo services, binds host ports to loopback, and uses Day 2-only built Vidi image tags, container names, networks, and volumes without mutating caller environment state.

V104: Compose selects Day 2 environment files through a base-file parameter that defaults production to `.env`, keeping the development overlay standard YAML and clean-checkout renderable.

V113: The lock activity paints a local non-black frame without waiting for remote imagery and remains best-effort screen pinning on unmanaged devices.

V115: Day 3 operations exercise Compose rendering, encrypted backup recovery, and hermetic deployment rollback without tags, image publication, production credentials, or production contact.

V132: The DNS image contains a compact read-only BoltDB index generated from a manifest with pinned upstream revision, URL, SHA-256, domain count, and Unlicense attribution for every category.

V150: The verified compact category index artifact is at most 256 MiB after deterministic Bolt compaction, and image construction fails before publication when the pinned dataset exceeds that ceiling.

V152: Category index construction is bounded-memory inside the production Docker builder and does not retain the multi-million-domain union or per-suffix category maps in Go heap; the image build must complete under the normal local/CI builder limit.

V154: DNS applies student-scoped domain and category policies by the selected student even when a dev created the override; direct developer overrides win over teacher overrides for the same policy key, and removal restores the teacher rule. Teacher-wide policy applies only to that teacher's students. Category ties use newest update then row ID, dashboard effective modes match DNS while preserving the caller's editable rule, and no legacy block cache may interpret an explicit `allow` rule as a block.

V157: Core embeds the IANA timezone database so the configured school timezone defines the immutable screen-time day range even in the minimal runtime image; it may not silently fall back to UTC for a valid zone.

V158: The headless Day 4-5 emulator smoke completes its denial, repair, offline reconciliation, and pull-only checks within the standard two-minute command budget and restores Usage Access plus per-app networking in a `finally` path.

V161: Every intentional Go blank import carries an inline purpose comment accepted by the repository's `revive` CI configuration.

V174: The local pre-commit Ruff hook and GitHub Admin lint workflow pin the same Ruff release so staged Python verification enforces the exact CI rule set.

V188: Leaving enrollment prevents late CameraX binding and releases every camera use case, barcode scanner, and executor exactly once; manual-token enrollment keeps camera hardware optional.

V191: Every release artifact has validated tag/version/code, Firebase package, non-debuggable manifest, production URL, signature certificate, and SHA-256; debug URLs, placeholder Firebase data, legacy public domains, or an invalid signature fail publication.

V215: Release DEX endpoint inspection is binary-safe, emits a distinct failure reason for each contract, and cannot fail a valid match because an upstream pipeline process receives SIGPIPE.

V218: Release endpoint inspection rejects Vidi-owned debug, placeholder, and legacy endpoints but does not reject dependency-owned loopback strings that cannot configure Vidi networking.

V219: Dashboard source-contract tests require dashboard-owned files in both a full checkout and the proxy's dashboard-only build context, while repository-wide surfaces are checked whenever those files are present.

V222: Production DNS keeps its fail-closed category-index health probe but grants at least 60 seconds of startup grace so the pinned index can be validated on the 4 GB production host before Compose counts probe failures.

V225: The proxied panel accepts `CF-Connecting-IP` only from Cloudflare's complete published IPv4/IPv6 proxy ranges before rate limiting or forwarding to Core; direct clients cannot forge their observed client address.
