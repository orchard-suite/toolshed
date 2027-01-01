# Toolshed

What may run on an estate's machines, where it came from, and whether
each machine holds it. Read `README.md` first.

This repository is public and estate-neutral. Every name in a test, an
example, or a doc comes from the fixture world:
https://github.com/orchard-suite/hedge/blob/main/docs/fixtures.md.

## Shape

Built to the suite architecture (the document `orchard/suite-architecture`
in the estate's Vantage hub) from its first commit.

| Path | Holds |
| --- | --- |
| `cmd/toolshed` | The one binary: `serve`, `migrate`, `token`, `shed check`, `shed chart`, `shed verify`, `intune`, `list`, `version`. Wiring only. |
| `internal/app` | Settings, checked at start, and the wiring of the modules and the machine door. |
| `internal/api` | The error body, request ids, the access log, cursors, and the route declarations `openapi.yaml` is generated from. |
| `internal/gate` | Service tokens on the machine door. The kit's `guard` stands in front of it: a route is shut to a caller nobody knows unless `public` in `internal/app/app.go` names it with why, and `TestEveryPortIsShut` holds that. |
| `internal/shed` | The shed file format: parse, check, and which packs a machine holds, with what was given and taken laid on it. |
| `internal/compare` | A report set against a shed. Pure: reads both, writes nothing. |
| `internal/machines` | The domain: the store (the only code that writes its tables), what was given and taken and by whom, the asks that wait for a second yes, routes, and agent tools. |
| `internal/tender` | Tender's ask and post, and the tools and files it keeps a machine by, behind platformkit's device door. |
| `internal/list` | The signed list Tender keeps machines by: built from the shed and the tools' files, by the estate's pipeline. |
| `internal/ports/registry` | The list port: the estate's container registry, which holds the list and its files. |
| `internal/ports/shedfile` | The shed port: a file the estate mounts, or one in memory. |
| `internal/ports/orrery` | The second-yes port: a change an administrator may not make alone is a run in the estate's Orrery. |
| `internal/ports/cosign` | The signature port: whether a release carries its signer's keyless signature, asked of the `cosign` command. |
| `internal/render/intune` | The Intune renderer (ORC-0078): the objects a shed's laptop packs need, the scripts they carry (`scripts/`), and apply over Microsoft Graph. |
| `internal/azure` | Signing in as the pod's workload identity, and signing with a key in Key Vault. |
| `internal/ports/entra` | The directory port: which of a ring's groups a person is in, from Entra over Graph. |
| `migrations` | Numbered SQL, forward only. A shipped file is never edited. |
| `reader` | Tender's agent-tooling reader, a module of its own. |
| `reader/keep` | What Tender keeps a machine's tools with: the list, its signature, and what goes where. In the reader's module. |

## Rules

- The hub installs nothing and commands no machine: it answers one that
  asks. It holds no key that signs, so it says who holds a tool and never
  what a tool is. `toolshed list` and `toolshed intune` are run by the
  estate's pipeline, never the hub.
- `reader/keep` puts on a machine only what a list signed by the estate's
  key names, each file checked against its digest. It changes a machine
  whole or not at all, touches nothing it did not put there, and leaves a
  machine as it is when anything is wrong. Nothing Claude Code needs to
  start may wait on the network.
- A renderer owns only the objects named with the estate's prefix, and
  deletes last, after every create and update.
- The scripts in `internal/render/intune/scripts` run on people's
  laptops. Each takes its values only through `__NAME__` placeholders the
  renderer fills, quoted for its language; the render tests parse every
  one, and the macOS scripts run against a local server.
- A route, a tool, and a command call the same domain code. A rule is
  written once.
- Every route is declared in its module's `Routes`; `openapi.yaml` is
  generated from them. After a route change run
  `TOOLSHED_WRITE_OPENAPI=1 go test ./internal/app -run TestDefinition`.
- Every error, on every route, is the one body: `error`, `code`,
  `requestId`, and `details`. A 500 never shows its message.
- An agent tool's answer is bounded, and names the call that reads more.
  A tool that changes something needs a personal token; today every tool
  only reads.
- Logs are JSON lines on stdout with `component`; never a token or a
  report's contents.
- `reader/` is its own module (`github.com/orchard-suite/toolshed/reader`)
  that Tender imports: the standard library only. Its exported surface
  (`Name`, `Version`, `Config`, `Read`, the report types) is a wire
  contract with Tender and with `internal/tender`; a change to the
  report's shape is a new report version, never an edit of version 1. The
  reader only reads, and runs a command line only to ask its version. A report
  never carries a path, a command's arguments, an environment value, a
  header, a URL's path or query, or a file's contents. Commit its changes
  scoped `reader`; they release as `reader/v<version>`.
- No file grows past 600 lines.

## Checks

```bash
make check
```

It runs gofmt, vet, every test (the store's against a throwaway Postgres
started from the binaries on `PATH`, or the server
`TOOLSHED_TEST_DATABASE_URL` names), vet of the reader for Windows, the
example shed, the file-size gate, and `helm lint`. First it runs `make scan`,
which fails on a security flaw the change adds, where code-scan is installed.

## Delivery

Agents push to main and land with `make land` (`make land BRANCH=<branch>`
from a worktree): `release-damnit land` runs `make check` on the tree that
lands and signs a landing proof the release verifies. CI verifies that
proof and builds at once through the pipeline kit, and runs `make check`
again as a witness in a run of its own. A release versions every `feat`
and `fix` since each package's last tag, builds
`ghcr.io/orchard-suite/toolshed:<version>` for `linux/amd64` and the
plugin and the binary (`cli-<version>`, for a Mac and for Linux, which an
estate's shed check runs) beside it, all signed, then moves the branch
`released`. The
reader tags `reader/v<version>` and builds nothing. Never edit `VERSION`,
the manifest, the chart's versions, the plugin's version, or
`CHANGELOG.md` by hand.
