# DNS category dataset

`manifest.json` is the reviewable source of truth for the frozen 18-category
catalog. Each entry pins the Block List Project feed to one immutable commit,
records its raw-feed SHA-256 and normalized unique suffix count, and carries
the upstream Unlicense attribution.

The Docker builder and the weekly update workflow download only those pinned
feeds while constructing or verifying the compact BoltDB index. The generated
`categories.db` is copied into the DNS image and is never downloaded or
reclassified by the production runtime. Raw feed snapshots are intentionally
not committed because the manifest is the reproducible, hash-checked input
record and the index is the runtime artifact.
