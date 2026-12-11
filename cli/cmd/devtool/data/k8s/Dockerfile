# Runtime image for the devtool's "k8s" preset, built from the local checkout.
FROM golang:trixie AS build
# The image pins GOTOOLCHAIN=local, which fails when go.mod needs a newer Go than the image has.
ENV GOTOOLCHAIN=auto
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# Unlike release builds, skips the databricks_kernel tag, whose ~95MB static library slows linking.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -tags minicore_disabled -o /rill cli/main.go

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git && rm -rf /var/lib/apt/lists/*
COPY --from=build /rill /usr/local/bin/rill
RUN useradd -m -u 1000 rill
USER rill
RUN rill runtime install-duckdb-extensions
ENTRYPOINT ["rill"]
