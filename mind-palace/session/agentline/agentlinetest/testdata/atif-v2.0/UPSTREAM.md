# Upstream

The JSON Schemas of ATIF v2.0 (Agent Trajectory Interchange Format) from
github.com/harbor-framework/atif at commit
`8fae085020bd737a3fc712cfbcae032cb8433c49`, Apache License 2.0 (`LICENSE`,
verbatim from upstream, which has no `NOTICE` for them).

| Here | Upstream | SHA-256 |
|---|---|---|
| `atif-record.schema.json` | `spec/v2.0/schema/atif-record.schema.json` | `6910641236e13b37c1b2cac9ad17d468c39d395cef778eaf7fb99533238c5262` |
| `canonical-actions.schema.json` | `spec/v2.0/schema/canonical-actions.schema.json` | `8a4fea5606868d569a97425ea63552ed29d901b37b1ca36759098bb69dedfd68` |
| `common-defs.schema.json` | `spec/v2.0/schema/common-defs.schema.json` | `d766d67d1b1c6647d29e2a7e8d83c54b6327520573a1b3e5696bdc24e996e8a2` |

All three are unchanged. Only tests read them; no program ships them. To take
a newer version, replace the files, this table and the commit together.
