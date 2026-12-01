# Reusable profile mapping

Copy this entire folder into another project. It is an independent Go module,
extracted from `backend/agents/vpc-design-agent`. It has no runtime dependency on
the migration application, its database, HTTP server, credentials, or IBM APIs.

## Run

Requires Go 1.26.4 or newer. From this folder:

```sh
go test ./...
go run ./examples/basic
```

The example prints JSON for Classic VSI, Classic bare metal, and arbitrary server
sizing. The YAML parser dependencies are pinned in `go.mod` and `go.sum`; Go needs
them available in its module cache or downloads them on the first run.

## Use in another Go application

Copy this folder to `./profile-mapping` beside the consuming application's
`go.mod`. From that application, run:

```sh
go mod edit -require=migration-tool/profile-mapping@v0.0.0
go mod edit -replace=migration-tool/profile-mapping=./profile-mapping
go mod tidy
```

Import and call:

```go
import profilemapping "migration-tool/profile-mapping"

mapping, err := profilemapping.RecommendVSI("B1.4x16x100", 4, 16)
if err != nil {
    return err
}
// mapping.TargetProfile == "bxf-4x16"
// Check mapping.MappingStatus before using the target.
```

Adjust the replace path if the folder lives elsewhere. If publishing your own
module, change its module path and the example import to your repository path.

## Mapping logic

| Function | Inputs | Decision |
| --- | --- | --- |
| `RecommendVSI` | Classic profile name, vCPU, RAM in GB | Prefer an exact normalized preset name. Otherwise use CPU/RAM only when all matching catalog rows agree on the same target. |
| `RecommendBareMetal` | Processor model, processor count, total physical cores, RAM in GB, category | Match processor topology and RAM. Processor name normalization accepts model identity variants when recommendations are unambiguous. Use the requested category or the existing category fallback policy. |
| `RecommendVSIForSize` | vCPU, RAM in GB | Choose the first general-purpose profile meeting both requirements, ordered by vCPU, RAM, then name. Useful for arbitrary on-premises sizes. |
| `RefreshProfileOptions` | A design represented as `map[string]any` | Populate alternative profiles and cost/balanced/performance/workload intent annotations without changing selected targets. |

Bare-metal categories: `significant_downsize`, `downsize`, `equivalent`, `upgrade`,
`significant_upgrade`, `bare_metal`. An empty category means `equivalent`. Pass a
listed category: the original function does not reject unknown categories.
For `equivalent`, fallback prefers upgrade, significant upgrade, downsize,
significant downsize, then bare metal. Always inspect `ResolvedCategory`; an
available fallback can reduce capacity.

`ProfileMapping` can be encoded directly with `encoding/json` and includes the
chosen profile, CPU/RAM, catalog version, resolution explanation, and matched
catalog details. `MappingStatus` is `mapped`, `fallback`, or `unresolved`.
An unresolved recommendation is returned with a nil error and an explanation;
errors indicate a catalog loading/validation failure. Exact VSI preset matching
takes precedence over the supplied CPU/RAM, preserving the original behavior.

`RefreshProfileOptions` expects the existing design shape:

```json
{
  "recommendation_set": {
    "vsi": {
      "mappings": [{
        "source": {"vcpus": 4, "ram_gb": 16},
        "target": {"profile": "bxf-4x16", "vcpus": 4, "ram_gb": 16}
      }]
    },
    "bare_metal": [{
      "mappings": [{
        "source": {
          "processor": "EPYC-7642-2.3GHz",
          "processor_count": 2,
          "total_cores": 96,
          "ram_gb": 256
        }
      }]
    }]
  }
}
```

Decode this shape with `encoding/json` into `map[string]any` so arrays have the
expected `[]any` representation. The function mutates the supplied design;
callers must coordinate concurrent access. Treat recommendation results and their
nested pointers as read-only, because some fields reference the shared catalog.

`ProcessorIdentity(value)` exposes strict Xeon/EPYC SKU extraction for upstream
normalizers. It returns an empty string for a family-only name. It does not infer
identity from size and does not change recommendation algorithms or catalog data.

## Files and catalog maintenance

- `fingerprint.go`: `CatalogFingerprint()` hashes both validated embedded YAML snapshots for caller provenance.
- `mappings.go`: catalog loading, validation, matching, sizing, and fallback logic.
- `profile_options.go`: alternative compute profiles and strategy intent defaults.
- `values.go`: the small value helpers needed by these files.
- `rules/`: embedded approved catalog snapshots (94 VSI and 214 bare-metal rows).
- `mappings_test.go`: original mapping regression tests, excluding diagram tests.
- `examples/basic/main.go`: runnable integration example.

The matching and option algorithms are copied from the application; only the
package name, standalone helper placement, and upstream-only generation comment
were changed. This folder is a snapshot and does not automatically track future
application changes. The unrelated design/diagram engine is excluded.

Catalogs load once per process using `sync.Once`. No Excel files are needed at
runtime. To update the snapshots, regenerate the upstream catalog YAML with
`tools/import_mapping_workbooks.py` in the original repository, copy the resulting
catalogs into `rules/`, review metadata and validation expectations, run tests,
and rebuild. Existing validation intentionally requires 94 VSI / 214 bare-metal
rows. Updating those baselines also requires reviewing the corresponding tests.

These are the application's workbook baselines. They do not query current cloud
profile availability, regional capacity, or prices. Intent defaults use catalog
heuristics rather than live pricing.
