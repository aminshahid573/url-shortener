# Deployment

## Docker image

Each release is pushed to `ghcr.io/aminshahid573/url-shortener` for amd64 and
arm64. It's a distroless image running as non-root, with two programs:
`/server` (`serve`, `migrate` or `version`) and `/keyctl`.

```sh
docker run --rm -p 8080:8080 -p 8081:8081 \
  -e DATABASE_URL='postgres://...' -e REDIS_URL='redis://...' \
  ghcr.io/aminshahid573/url-shortener:1.0.0
```

The frontend has its own image, built from `web/Dockerfile`. It's nginx with
the built app; set `API_UPSTREAM` to the Go server's address.

## Kubernetes

`deploy/k8s` uses Kustomize:

```
base/                  the server
overlays/dev/          plus throwaway PostgreSQL and Redis
overlays/production/   plus ingress, TLS, ServiceMonitor and alerts
```

Try it on kind, minikube or k3d:

```sh
kubectl apply -k deploy/k8s/overlays/dev
kubectl -n url-shortener-dev port-forward svc/url-shortener 8080:80
```

For production, create the secret with your database and Redis addresses,
change `BASE_URL`, the ingress host and `TRUSTED_PROXIES` to match your setup,
and apply:

```sh
kubectl create namespace url-shortener
kubectl -n url-shortener create secret generic url-shortener \
  --from-literal=DATABASE_URL='postgres://...' \
  --from-literal=REDIS_URL='rediss://...'
kubectl apply -k deploy/k8s/overlays/production
```

The production overlay expects the Prometheus Operator, the nginx ingress
controller and a cert-manager issuer called `letsencrypt`.

Create an API key and an admin account inside the cluster. The admin panel
has no Service or Ingress on purpose; use a port-forward:

```sh
kubectl -n url-shortener exec deploy/url-shortener -- /keyctl create -name admin
kubectl -n url-shortener exec -it deploy/url-shortener -- /keyctl admin create -username shahid
kubectl -n url-shortener port-forward deploy/url-shortener 8081
```

What the manifests take care of:

- migrations run in an init container before the server starts
- rolling updates never drop below the current capacity
- 3 to 20 replicas, scaled on CPU (the HPA owns the replica count)
- pods spread across zones and nodes, and at most one is evicted at a time
- non-root, read-only filesystem, no extra Linux capabilities
- a NetworkPolicy that only lets in the ingress controller and Prometheus

## AWS

`deploy/terraform/aws` creates a VPC, an EKS cluster, PostgreSQL on RDS and
Valkey on ElastiCache, with the database and cache reachable only from the
cluster. Its [README](../deploy/terraform/aws/README.md) has the steps.

## Argo CD

```sh
kubectl apply -k deploy/argocd
```

This registers the dev and production overlays with Argo CD, which then keeps
the cluster in line with `main`. Releasing to production is a commit that
changes the image tag in `overlays/production`.

## Releases

Push a tag:

```sh
git tag v1.0.0
git push origin v1.0.0
```

GitHub Actions then builds binaries for Linux and macOS, builds and pushes the
image, attaches an SBOM and build provenance, and signs the image with
Sigstore. Check a signature with:

```sh
cosign verify ghcr.io/aminshahid573/url-shortener:1.0.0 \
  --certificate-identity-regexp 'https://github.com/aminshahid573/url-shortener/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Upgrades

Migrations only add things, so the old version keeps working while the new
one rolls out. To run them yourself, set `DATABASE_AUTO_MIGRATE=false` and run
`server migrate` first.

One exception: migration `0009` changes how duplicate clicks are detected, so
old servers can't save clicks until they're replaced. With Redis nothing is
lost, because the new servers pick those clicks up from the stream. On a big
`clicks` table, run `server migrate` before the rollout, since it also splits
existing clicks into monthly partitions.
