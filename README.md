# operator-foundry
Go CLI for Konflux operator pipeline tasks

**Container image:** `quay.io/konflux-ci/operator-foundry`

---

## Usage

## `fbc` commands

`--dockerfile` is resolved as given (relative to the current working
directory, or absolute) if that path exists; otherwise it is resolved
relative to `--build-context`. This supports Dockerfiles in a subdirectory
of the build context, e.g. `--dockerfile catalog.Dockerfile --build-context
v5.0` resolves to `v5.0/catalog.Dockerfile`.

### `fbc check-lifecycle-eligibility`

Checks whether the File-Based Catalog (FBC) is eligible for lifecycle
injection, based on whether all OCP versions targeted by the Dockerfile are
>= the minimum supported version.

If the base image tag is not a fixed OCP version but references a build ARG
(e.g. `FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:${CATALOG_VERSION}`),
pass its value with `--build-arg` so it resolves to the same tag the image is
actually built with. If omitted, the ARG's own default value from the
Dockerfile is used instead.

```bash
operator-foundry fbc check-lifecycle-eligibility \
  --dockerfile <path-to-Dockerfile> \
  --build-context <path-to-build-context> \
  [--build-arg KEY=VALUE]... \
  [--output <path-to-output-file>]
```

| Scenario | Behavior |
|---|---|
| Dockerfile cannot be parsed | Exits with error |
| Base image tag references an ARG with no default and no matching `--build-arg` | Exits with error |
| All targeted OCP versions >= 5.0 | Writes `true`, exit 0 |
| Not all targeted OCP versions >= 5.0 | Writes `false`, exit 0 |

### `fbc check-related-images-mediatype`

Checks whether a list of related bundle images use OCI mediaType that is
compatible with the target OCP version. Images with an OCI mediaType are
incompatible with OCP versions earlier than v4.21.

The related images are provided as a JSON file containing a list of image
references. Optionally pass `--image-mirror-set-path` with an
ImageDigestMirrorSet YAML file so unreachable original pullspecs are retried
via configured mirrors. Matching follows OpenShift IDMS rules: the longest
path-segment prefix `source` wins, and the mirrored pullspec is built by
replacing that source prefix with each mirror entry (suffix path, tag, and
digest preserved).

Registry credentials are resolved by `go.podman.io/image/v5`, the same lookup Skopeo uses.

```bash
operator-foundry fbc check-related-images-mediatype \
  --ocp-version <version> \
  --related-images-json-path <path-to-json> \
  [--image-mirror-set-path <path-to-idms-yaml>] \
  [--output <path-to-output-file>]
```

| Scenario | Behavior |
|---|---|
| Related images JSON cannot be read or parsed | Exits with error |
| OCP version is malformed | Exits with error |
| ImageDigestMirrorSet path is set but the file is invalid | Exits with error |
| ImageDigestMirrorSet path is set but the file is missing/unreadable | Warns and continues without mirrors |
| OCP version >= 4.21 (OCI supported natively) | Writes `SUCCESS` result, exit 0 (check skipped) |
| All related images use compatible mediaType | Writes `SUCCESS` result, exit 0 |
| One or more images use incompatible mediaType or cannot be fetched | Writes `FAILURE` result with counts of incompatible-mediaType and unavailable images in the note |

### `fbc get-packages`

Determines the OLM packages included in a File-Based Catalog (FBC) by parsing
the `COPY`/`ADD` instructions in the provided Dockerfile and inspecting the
corresponding catalog subdirectories in the build context.

If a `COPY`/`ADD` source path references a build ARG (e.g. `COPY
./${INPUT_DIR}/ /configs/my-operator`), pass its value with `--build-arg` so
it resolves to the same path the image is actually built with. If omitted,
the ARG's own default value from the Dockerfile is used instead.

```bash
operator-foundry fbc get-packages \
  --dockerfile <path-to-Dockerfile> \
  --build-context <path-to-build-context> \
  [--build-arg KEY=VALUE]... \
  [--skip-packages <comma-separated-names>] \
  [--output <path-to-output-file>]
```

| Scenario | Behavior |
|---|---|
| Dockerfile cannot be parsed | Exits with error |
| No `COPY`/`ADD` targeting `/configs` found | Exits with error |
| No packages found in catalog directories | Exits with error |
| All packages filtered by `--skip-packages` (with `--output`) | Writes empty (0-byte) output file, exit 0 |
| All packages filtered by `--skip-packages` (without `--output`) | No stdout output, exit 0 |

### `fbc inject-lifecycle`

Injects pre-generated `lifecycle.json` files into the catalog source directories
for the given OLM packages. Does not check lifecycle-injection eligibility —
callers should run `fbc check-lifecycle-eligibility` first.

If a `COPY`/`ADD` source path references a build ARG (e.g. `COPY ./${INPUT_DIR}/ /configs/my-operator`), pass its value with `--build-arg` so
the actual catalog directory on disk can be located. If omitted, the ARG's
own default value from the Dockerfile is used instead.

```bash
operator-foundry fbc inject-lifecycle \
  [--dockerfile <path-to-Dockerfile>] \
  --build-context <path-to-build-context> \
  --packages <comma-separated-package-names> \
  --lifecycle-dir <path-to-lifecycle-dir> \
  [--build-arg KEY=VALUE]... \
  [--catalog-path <catalog-dir-relative-to-build-context>]
```

`--dockerfile` is required unless `--catalog-path` is set.

`--catalog-path` is an optional shortcut that bypasses Dockerfile parsing. When
provided, it is treated as the parent catalog directory (relative to
`--build-context`) and `lifecycle.json` is injected into `<catalog-path>/<package>/`
for each package. Use this when all `COPY` instructions targeting `/configs` use
`--from=<stage>`.

| Scenario | Behavior |
|---|---|
| Dockerfile cannot be parsed (no `--catalog-path`) | Exits with error |
| All `COPY`/`ADD` instructions targeting `/configs` use `--from=<stage>` | Exits with error — advises use of `--catalog-path` |
| `lifecycle.json` missing for a package | Exits with error |
| lifecycle schema already exists at destination | Exits with error — refuses to overwrite |
| No matching catalog directory found for package (no `--catalog-path`) | Exits with error |
| Invalid package name (path traversal, empty) | Exits with error |
| Destination path deeper than `/configs/<package-name>` (no `--catalog-path`) | Exits with error — not a valid FBC path |

### `fbc validate`

Resolves and inspects a file-based catalog (FBC) image. OCP versions come from
`dev.konflux-ci.fbc.openshift.versions`, then `com.redhat.fbc.openshift.version`,
then the parent image tag. The parent-image allowlist is skipped only when those
versions came from a label and every version is 4.15 or newer; otherwise the
allowlist still runs. The command extracts the image filesystem and selects a
bundled `opm` binary for the highest OCP version. `IMAGES_PROCESSED` stays with
the existing inspect step. Validation checks that run after setup in the Tekton
`validate-fbc` task are not implemented yet in Go.

```bash
operator-foundry fbc validate \
  --image-url <fbc-image-reference> \
  --image-digest <fbc-image-digest> \
  --output-dir <output-directory>
```

| Flag | Required |
|---|---|
| `--image-url` | Yes |
| `--image-digest` | Yes |
| `--output-dir` | Yes |

| Scenario                                                                              | Behavior                                                    |
| ------------------------------------------------------------------------------------- | ----------------------------------------------------------- |
| Setup succeeds                                                                        | Prints setup summary on stderr                              |
| Post-setup validation checks                                                          | Reported as not implemented; command exits with an error    |
| Label list of versions all 4.15 or newer                                              | Skips the parent-image allowlist; setup continues           |
| Setup failure before extract (labels, OCP, allowlist/catalog path)                    | Exits with error; no extract temp directory is created      |
| Setup failure after extract (extract, catalog dir, opm)                               | Exits with error; temporary extract directory is removed    |

---

### `make-result-json`

Generates a Tekton `TEST_OUTPUT` JSON result for use in pipeline tasks.

```bash
operator-foundry make-result-json \
  --result <SUCCESS|FAILURE|ERROR|WARNING|SKIPPED> \
  [--note <note>] \
  [--namespace <namespace>] \
  [--successes <n>] \
  [--failures <n>] \
  [--warnings <n>]
```

| Scenario | Behavior |
|---|---|
| Invalid result value | Exits with error |
| `--result` not provided | Exits with error |

---

## Development

### Prerequisites

- Go 1.26.6+
- `golangci-lint` for linting

### Commands

```bash
make build   # build the binary to bin/operator-foundry
make test    # run all tests
make lint    # run linter
make clean   # remove build artifacts
```

### Verify

```bash
./bin/operator-foundry --help
./bin/operator-foundry fbc --help
./bin/operator-foundry fbc check-lifecycle-eligibility --help
./bin/operator-foundry fbc check-related-images-mediatype --help
./bin/operator-foundry fbc get-packages --help
./bin/operator-foundry fbc inject-lifecycle --help
./bin/operator-foundry fbc validate --help
```

---

## License

Apache License 2.0