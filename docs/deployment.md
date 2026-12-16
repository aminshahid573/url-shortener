# Deployment

The service is one binary that needs PostgreSQL and, optionally, Redis. You
can run it as a Docker container or on Kubernetes.

## Docker image

Images are published to GitHub Container Registry when a release is tagged:

```sh
docker pull ghcr.io/aminshahid573/url-shortener:1.0.0
```

The image is based on distroless, runs as a non-root user, and works on both
amd64 and arm64. It contains two programs:

- `/server` (the default): run `serve`, `migrate` or `version`
- `/keyctl`: manage API keys

```sh
docker run --rm -p 8080:8080 \
  -e DATABASE_URL='postgres://...' \
  -e REDIS_URL='redis://...' \
  ghcr.io/aminshahid573/url-shortener:1.0.0
```

Build it yourself with:

```sh
docker build -t url-shortener .
```

## Docker Compose

`compose.yaml` runs the app with PostgreSQL and Redis. It is meant for local
use; the database password is in the file.

```sh
make up      # start
make down    # stop
```

## Kubernetes

The manifests in `deploy/k8s` use Kustomize:

```
deploy/k8s/
  base/                  the app itself
  overlays/dev/          adds throwaway PostgreSQL and Redis
  overlays/production/   adds ingress, TLS, monitoring and alerts
```

### Try it on a local cluster

Works with kind, minikube or k3d. The dev overlay pulls
`ghcr.io/aminshahid573/url-shortener:latest`, which exists after the first
release.

```sh
kubectl apply -k deploy/k8s/overlays/dev
kubectl -n url-shortener-dev port-forward svc/url-shortener 8080:80
```

PostgreSQL in the dev overlay has no persistent volume, so data is lost when
its pod restarts.

### Production

The production overlay expects a managed PostgreSQL and Redis. Put their
addresses in a secret first. It is not stored in git:

```sh
kubectl create namespace url-shortener
kubectl -n url-shortener create secret generic url-shortener \
  --from-literal=DATABASE_URL='postgres://...' \
  --from-literal=REDIS_URL='rediss://...'
```

Then change these to match your setup:

- `BASE_URL` and the ingress host in `overlays/production` (they say `sho.rt`)
- `TRUSTED_PROXIES` in `base/configmap.yaml`
- the image tag in `overlays/production/kustomization.yaml`

And apply:

```sh
kubectl apply -k deploy/k8s/overlays/production
```

The production overlay uses a `ServiceMonitor` and a `PrometheusRule`, which
need the Prometheus Operator. It also assumes the nginx ingress controller and
cert-manager with an issuer named `letsencrypt`.

Create the first API key from inside the cluster:

```sh
kubectl -n url-shortener exec deploy/url-shortener -- /keyctl create -name admin
```

### What the manifests do

- Migrations run in an init container before the app starts. Several pods
  starting at once wait on a database lock, so they never run twice.
- Rolling updates never take a pod down before its replacement is ready.
- Before a pod stops, it waits 5 seconds so the load balancer stops sending
  it traffic, then finishes running requests.
- 3 to 20 replicas, scaled on CPU. Scaling down is slow on purpose, since
  traffic to short links comes in bursts.
- At most one pod is taken down at a time during node maintenance.
- Pods are spread across zones and nodes.
- Containers run as non-root with a read-only filesystem and no extra
  permissions. The production namespace enforces this.
- Go's memory and CPU settings follow the container limits.
- A network policy only lets in traffic from the ingress controller and
  Prometheus.

CI checks every overlay against the Kubernetes schemas on each push.

## Releases

Push a version tag:

```sh
git tag v1.0.0
git push origin v1.0.0
```

GitHub Actions then:

1. builds `url-shortener` and `keyctl` for Linux and macOS (amd64 and arm64)
   and attaches them to a GitHub release,
2. builds the Docker image for amd64 and arm64 and pushes it to
   `ghcr.io/aminshahid573/url-shortener` as `1.0.0`, `1.0`, `latest` and
   `sha-<commit>`,
3. attaches an SBOM (a list of everything in the image) and build provenance,
4. signs the image with Sigstore.

Anyone can check that an image was built by this repository's workflow:

```sh
cosign verify ghcr.io/aminshahid573/url-shortener:1.0.0 \
  --certificate-identity-regexp 'https://github.com/aminshahid573/url-shortener/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Upgrading

The migrations so far are backward compatible: they add tables, columns and
indexes, and never remove anything the previous version uses. So the old
version keeps working while the new one rolls out, and rolling updates need
no downtime. Keep it that way when adding migrations.

To run migrations yourself instead of on startup, set
`DATABASE_AUTO_MIGRATE=false` and run:

```sh
server migrate
```
