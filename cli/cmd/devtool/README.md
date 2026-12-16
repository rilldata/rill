# `cli/cmd/devtool`

## Examples

Start a cloud development environment (automatically refreshes `.env` and switches the CLI to `dev`):
```bash
rill devtool start cloud
```

Authenticate and deploy the `github.com/rilldata/rill-examples/rill-openrtb-prog-ads` project in your dev environment:
```bash
rill devtool seed cloud
```

Start a clean cloud development environment:
```bash
rill devtool start cloud --reset
```

Start a cloud development environment without the runtime:
```bash
rill devtool start cloud --except runtime
```

Start a cloud development environment with only the admin server and external dependencies (Postgres, etc.):
```bash
rill devtool start cloud --only admin,deps
```

Start a cloud development environment that provisions each deployment's runtime in Kubernetes (see [Kubernetes](#kubernetes)):
```bash
rill devtool start k8s
```

Start a local development environment:
```bash
rill devtool start local
```

Manually switch between cloud environments:
```bash
rill devtool switch-env stage
```

Capture your current `.env` file and distribute it to other users of the devtool:
```bash
rill devtool dotenv upload cloud 
```

To advance time in a billing subscription:
```bash
rill devtool subscription advance-time
```
Check [admin/billing/README.md](../../../admin/billing/README.MD) for more information.

## Services started by the devtool

### Cloud

- UI: `http://localhost:3000`
- Admin HTTP: `http://localhost:8080`
- Admin gRPC: `http://localhost:8080`
- Admin debug: `http://localhost:6060`
- Runtime HTTP: `http://localhost:8081`
- Runtime gRPC: `http://localhost:8081`
- Runtime debug: `http://localhost:6061`
- Postgres: `http://localhost:5432`
- Redis: `http://localhost:6379`
- Zipkin UI: `http://localhost:9411`
- Prometheus UI: `http://localhost:9412`

### Kubernetes

Same as Cloud, except that each deployment gets its own runtime, provisioned by admin's Kubernetes provisioner like in Rill Cloud:

- Runtimes: `http://<provision ID>.localhost:8081`, served by a Traefik ingress controller in the cluster

### Local

- UI: `http://localhost:3001`
- Runtime HTTP: `http://localhost:9009`
- Runtime gRPC: `http://localhost:49009`
- Runtime debug: `http://localhost:6060`

## How it works

The devtool is simply a convenience wrapper that:

1. Starts the services that make up our "local" and "cloud" experiences in the correct order/configuration for a development environment
2. Uses Docker compose to start cloud dependencies
3. Uses the `gs://rill-devtool` GCS bucket to share `.env` files for local development
4. Manipulates the `~/.rill` configuration files to re-direct CLI commands to dev/staging backends
5. Advances time in billing subscriptions to test thresholds.

## Kubernetes

The `k8s` preset is useful for testing provisioning flows, such as runtime restarts, hibernation, upgrades and rollbacks between Rill versions.

It requires Docker Desktop with Kubernetes enabled (Settings > Kubernetes) and `kubectl`.
It only uses the `docker-desktop` context, through a kubeconfig it writes to the state directory, so it can't touch other clusters.

On each start, it:

1. Installs Traefik and the `rill-devtool` namespace from `data/k8s/cluster.yaml`
2. Builds the runtime image from your checkout (`data/k8s/Dockerfile`), which takes a few minutes on the first run
3. Restarts existing runtimes on `latest` so they pick up the new image
4. Starts admin with a `k8s` provisioner (using the templates in `data/k8s/templates`) as the default

Pass `--except runtime` to skip steps 2 and 3 when you didn't change runtime code.
`--reset` also deletes the `rill-devtool` namespace.

Runtimes use the image tagged with their Rill version, which is `latest` by default.
To test switching versions, build that version's checkout with this Dockerfile, then pin the project to it in the dev admin (`<version>` is a release tag or full commit SHA):
```bash
docker --context desktop-linux build --builder desktop-linux -f cli/cmd/devtool/data/k8s/Dockerfile -t rill-devtool-runtime:<version> <path to checkout>
rill sudo project edit <org> <project> --prod-version <version>
```

Runtimes reach admin and its JWKS on `localhost:8080` through a sidecar that forwards to `host.docker.internal`.
