# `runtime`

The runtime a data infrastructure proxy and orchestrator – our data plane. It connects to data infrastructure and is responsible for dashboard queries, parsing code files, reconciling infra state, implementing connectors, enforcing (row-based) access policies, scheduling tasks, triggering reports, and much more.

It's designed as a modular component that can be embedded in local applications (as it is into Rill Developer) or deployed stand-alone in a cloud environment.

## Code structure

The base directory contains a `Runtime` type that represents the lifecycle of the runtime. It ties together the sub-directories:

- `client` contains a Go client library for connecting to a runtime server.
- `drivers` contains interfaces and drivers for external data infrastructure that the runtime interfaces with (like DuckDB and Druid).
- `metricsview` contains the metrics layer that converts metrics definitions and queries to raw SQL queries.
- `parser` contains logic for parsing Rill projects.
- `pkg` contains utility libraries.
- `queries` contains the underlying implementation of the analytical APIs used for profiling and dashboards (note: gradually being replaced by `resolvers/`)
- `reconcilers` contains logic that for each project resource reconciles the desired state expressed in code with the actual state observed in external data systems.
- `resolvers` contains implementations of a unified interface for resolving data queries, which is used in the metrics APIs, alerts, reports, and more.
- `server` contains a server that implements the runtime's APIs.
- `storage` contains logic that wraps a project's persistent file storage (on disk and in an object store).
- `testruntime` contains helper functions for initializing a test runtime with test data and test connectors.

## Development

### Developing the local application

Run `rill devtool local`. You need to stop and restart it using ctrl+C when you make code changes.

### Developing for cloud

In one terminal, start a full cloud development environment except the runtime:
```bash
rill devtool start cloud --except runtime
```

In a separate terminal, start a runtime server:
```bash
go run ./cli runtime start
```

Optionally, deploy a seed project:
```bash
rill devtool seed cloud
```

### Running tests

You can run the short test suite, which skips tests that need credentials or are slow, using:
```bash
go test -short ./runtime/...
```
Some of these tests start local containers, so they need Docker.

Other tests are gated by the `RILL_RUNTIME_TEST_MODE` environment variable (see `runtime/testruntime/testmode`), which can also be set in a `.env` file at the repo root along with the test credentials:
- `RILL_RUNTIME_TEST_MODE=expensive` also runs expensive tests, i.e. tests marked with `testmode.Expensive` that need cloud services or are slow.
- `RILL_RUNTIME_TEST_MODE=eval` also runs evals, i.e. tests that make live LLM completions (marked with `testmode.Eval`, which `testruntime` calls when a test sets `AIConnector`). Their outcome depends on the model's answers, so the expensive mode skips them. Evals save their transcripts to `runtime/ai/evals/`. For example: `RILL_RUNTIME_TEST_MODE=eval go test ./runtime/ai/ -run TestAnalystBasic -v`.

Without `-short` or a test mode, expensive tests and evals fail instead of being skipped silently.
CI runs `-short` on pull requests, the expensive tests in the scheduled `go-cover.yml` workflow, and evals in the scheduled `go-ai-evals.yml` workflow.
`go-ai-evals.yml` runs a fixed list of packages, so when you add the first eval to a package, add the package to its `--packages` list; no other workflow runs evals.

## Configuration

The runtime server is configured using environment variables parsed in `cli/cmd/runtime/start.go`.

## Adding a new endpoint

We define our APIs using gRPC and use [gRPC-Gateway](https://grpc-ecosystem.github.io/grpc-gateway/) to map the RPCs to a RESTful API. See `proto/README.md` for details.

To add a new endpoint:
1. Describe the endpoint in `proto/rill/runtime/v1/api.proto`
2. Re-generate gRPC and OpenAPI interfaces by running `make proto.generate`
3. Copy the new handler signature from the `RuntimeServiceServer` interface in `proto/gen/rill/runtime/v1/api_grpc_pb.go`
4. Paste the handler signature and implement it in a relevant file in `runtime/server/`

## Adding a new analytical query endpoint

1. Add a new endpoint for the query by following the steps in the section above ("Adding a new endpoint")
2. Implement the query in `runtime/queries` by following the instructions in `runtime/queries/README.md`

## Using a DuckDB nightly build

The following steps apply for macOS, but a similar approach should work for Linux.

1. Download the latest DuckDB nightly from Github from the "Artifacts" section on the newest workflow run [here](https://github.com/duckdb/duckdb/actions?query=branch%3Amaster+event%3Arepository_dispatch+workflow%3AOSX))
2. Unzip the downloaded archive and copy the `libduckdb.dylib` file in the `libduckdb-osx-universal` folder to `/usr/local/lib`
  - You must use the command-line to copy the file. If you touch it using the Finder, macOS will quarantine it. To remove a quarantine, run: `xattr -d com.apple.quarantine libduckdb.dylib`.
3. DuckDB usually does not support older file formats, so delete the `stage.db` and `stage.db.wal` files in your `dev-project`
4. Add the flag `-tags=duckdb_use_lib` when running `go run` or `go build` to use the nightly build of DuckDB
  - If testing the local frontend, you need to temporarily set it in the `dev-runtime` script in `package.json`
  - For details, see [Linking DuckDB](https://github.com/marcboeker/go-duckdb#linking-duckdb)

Note: DuckDB often makes breaking changes to its APIs, so you may encounter other errors when using a dev version of DuckDB.
