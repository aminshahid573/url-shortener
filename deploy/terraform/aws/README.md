# AWS infrastructure

Terraform for running url-shortener on AWS:

- a VPC across three availability zones, with a NAT gateway per zone and flow logs
- an EKS cluster with a managed node group (Graviton by default)
- PostgreSQL on RDS: encrypted, Multi-AZ, 14 days of backups, password managed by RDS
- Valkey on ElastiCache: primary and replica, TLS, auth token, never evicts the click stream
- an IAM role for External Secrets Operator, so pods always get the current database password

The database and cache only accept connections from the cluster nodes.

## Apply

You need Terraform 1.10 or newer and an S3 bucket for the state. The state
contains the Valkey auth token, so keep the bucket private, versioned and
encrypted.

```sh
cd deploy/terraform/aws
cp backend.hcl.example backend.hcl            # set your bucket
cp terraform.tfvars.example terraform.tfvars  # set your networks
terraform init -backend-config=backend.hcl
terraform apply
$(terraform output -raw configure_kubectl)
```

Creating the cluster takes about 15 minutes, the database about 10.

## Connect the application

RDS rotates the database password every 7 days, so a secret copied by hand
would stop working. Install [External Secrets Operator](https://external-secrets.io)
and let it keep the `url-shortener` secret up to date:

```sh
helm repo add external-secrets https://charts.external-secrets.io
helm install external-secrets external-secrets/external-secrets \
  --namespace external-secrets --create-namespace
```

Then apply the following, with the values from `terraform output`:

```yaml
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata:
  name: aws
spec:
  provider:
    aws:
      service: SecretsManager
      region: eu-west-1 # terraform output -raw region
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: url-shortener
  namespace: url-shortener
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: aws
  target:
    name: url-shortener
    template:
      data:
        # terraform output -raw database_endpoint and database_name
        DATABASE_URL: "postgres://{{ .username }}:{{ .password | urlquery }}@DATABASE_ENDPOINT/shortener?sslmode=require"
        REDIS_URL: "{{ .redis_url }}"
  data:
    - secretKey: username
      remoteRef:
        key: DATABASE_MASTER_SECRET_ARN # terraform output -raw database_master_secret_arn
        property: username
    - secretKey: password
      remoteRef:
        key: DATABASE_MASTER_SECRET_ARN
        property: password
    - secretKey: redis_url
      remoteRef:
        key: APP_SECRET_ARN # terraform output -raw app_secret_arn
        property: REDIS_URL
```

Finally deploy the application:

```sh
kubectl apply -k deploy/k8s/overlays/production
```

The production overlay expects an ingress controller; see
[docs/deployment.md](../../../docs/deployment.md).

## Tear down

Deletion protection is on for the database. Set `deletion_protection = false`,
apply, then `terraform destroy`. A final snapshot of the database is kept.
