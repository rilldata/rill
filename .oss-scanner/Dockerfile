# Build environment for Anthropic's OSS Scanner (https://red.anthropic.com/oss-scanner/).
#
# Builds Rill from the checkout at /src and keeps everything needed to build and test it offline: the Go module cache,
# the npm workspaces' node_modules, a `rill` binary with the web UI embedded, and the DuckDB extensions that the runtime
# loads. The scanner builds this file with network access and runs everything after it with the network disabled.
#
# Try it locally from the repository root:
#   docker build -f .oss-scanner/Dockerfile -t rill-oss-scanner .
#   docker run --rm -it --network=none rill-oss-scanner
FROM docker.io/library/golang:1.26-bookworm

ENV DEBIAN_FRONTEND=noninteractive \
    CGO_ENABLED=1 \
    NODE_OPTIONS=--max-old-space-size=4096 \
    TESTCONTAINERS_RYUK_DISABLED=true

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates build-essential git curl jq make unzip procps \
    && rm -rf /var/lib/apt/lists/*

# Tests that use git (project repos, the GitHub integration) need an identity.
RUN git config --system user.name "Rill OSS Scanner" \
    && git config --system user.email "oss-scanner@localhost"

# Node.js 22 (the version in .nvmrc) from the official image.
COPY --from=docker.io/library/node:22-bookworm /usr/local/bin/node /usr/local/bin/node
COPY --from=docker.io/library/node:22-bookworm /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && node --version && npm --version

# scanner contract: the checkout lives inside the image, at /src
COPY . /src
WORKDIR /src

# Go dependencies. If go.mod asks for a newer Go than this image has, the toolchain is downloaded here and stays in
# the module cache for offline use.
RUN go mod download && go version

# Frontend dependencies for every workspace (web-common, web-local, web-admin, web-mcp-app, ...), so the UI can be
# built and its unit tests run offline.
RUN npm ci --no-audit --no-fund

# Build the Rill Developer UI and embed it in the CLI, as `make cli.prepare` does. The examples and the multi-platform
# DuckDB extension bundles that `make cli` also embeds are left out: they are not needed to exercise the code.
RUN npm run build \
    && rm -rf cli/pkg/web/embed/dist && mkdir -p cli/pkg/web/embed/dist \
    && cp -r web-local/build/* cli/pkg/web/embed/dist/ \
    && (make runtime.mcpapp.embed || echo "WARNING: MCP Apps widget build failed; the runtime works without it")

# The `rill` binary (CLI, local app, runtime server and admin server in one), built like the release.
# The Databricks kernel bindings link a static library with -l:<file>, which cgo only accepts when allowed.
ENV CGO_LDFLAGS_ALLOW='-l:libdatabricks_sql_kernel\.a'
RUN go build -tags databricks_kernel,minicore_disabled -o /usr/local/bin/rill ./cli \
    && rill version

# DuckDB fetches its extensions at runtime. Install them now so the runtime and its tests work with no network.
RUN rill runtime install-duckdb-extensions

# Compile every package once so later builds and reproducers are fast.
RUN go build ./...

# Baseline tests for the security-sensitive areas: runtime auth and access policies, the metrics SQL layer, the
# parser and token handling. A failing test must not abort the build. Tests that need Docker (testcontainers) or
# cloud credentials skip themselves or fail here; that is expected.
RUN go test -short -p 4 -timeout 15m \
      ./runtime/server/auth/... ./runtime/metricsview/... ./runtime/parser/... ./runtime/pkg/duckdbsql/... \
      ./admin/pkg/authtoken/... ./admin/pkg/urlutil/... ./runtime/pkg/securetoken/... ./runtime/pkg/safehttp/... \
    || echo "WARNING: baseline Go tests reported failures"

# Reproducers and patches must build with the network disabled.
ENV GOPROXY=off \
    GOSUMDB=off

CMD ["bash"]
