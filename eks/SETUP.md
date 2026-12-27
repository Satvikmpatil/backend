# Rebuilding the AWS setup from scratch

Everything the pipeline (`.github/workflows/deploy.yml`) expects, in the order to create it.
Region: `ap-south-1`. Replace `<ACCOUNT_ID>` with your AWS account id
(`aws sts get-caller-identity --query Account --output text`).

> If the account id is not `651706755068`, update it in `eks/deployment.yaml` (image)
> and `eks/aws-auth.yaml` (IAM user ARN).

## 1. Container registry (ECR)
```
aws ecr create-repository --repository-name simplebank --region ap-south-1
```

## 2. Database (RDS PostgreSQL)
Create from the console (or CLI): engine PostgreSQL 14+, database name `simple_bank`,
a master user/password, and **a security group that allows port 5432 from the EKS
nodes' security group** (not from the whole internet).
The server runs migrations itself on startup, so no manual migrate step is needed.

DB_SOURCE format:
`postgresql://<user>:<password>@<rds-endpoint>:5432/simple_bank`
(keep `?sslmode=require`: the server refuses `sslmode=disable` unless `ENVIRONMENT=dev`)

## 3. Secrets Manager: secret named `simple_bank`
`deploy.yml` copies this JSON into the Kubernetes Secret `simple-bank-env` on every
deploy; the pods read it as environment variables (it is never built into the image).
Keys (see `app.env.example`):
```
aws secretsmanager create-secret --name simple_bank --region ap-south-1 --secret-string '{
  "ENVIRONMENT": "production",
  "DB_SOURCE": "postgresql://<user>:<password>@<rds-endpoint>:5432/simple_bank?sslmode=require",
  "MIGRATION_URL": "file://db/migration",
  "HTTP_SERVER_ADDRESS": "0.0.0.0:8080",
  "GRPC_SERVER_ADDRESS": "0.0.0.0:9090",
  "REDIS_ADDRESS": "simple-bank-redis:6379",
  "TOKEN_SYMMETRIC_KEY": "<openssl rand -hex 16>",
  "ACCESS_TOKEN_DURATION": "15m",
  "REFRESH_TOKEN_DURATION": "24h",
  "EMAIL_SENDER_NAME": "Simple Bank",
  "EMAIL_SENDER_ADDRESS": "<gmail address>",
  "EMAIL_SENDER_PASSWORD": "<gmail app password>",
  "VERIFY_EMAIL_BASE_URL": "https://<your-domain>/verify_email?email_id=%d&secret_code=%s",
  "ALLOWED_ORIGINS": "https://<your-frontend-domain>"
}'
```
`REDIS_ADDRESS=simple-bank-redis:6379` matches `eks/redis.yaml`.
Leave `EMAIL_SENDER_PASSWORD` empty to only log emails instead of sending.

## 4. EKS cluster
The pipeline runs `aws eks update-kubeconfig --name simple_bank`, so the cluster
must be named **`simple_bank`**:
```
eksctl create cluster --name simple_bank --region ap-south-1 \
  --nodegroup-name workers --node-type t3.small --nodes 2
aws eks update-kubeconfig --name simple_bank --region ap-south-1
```
Make sure the cluster can reach RDS (same VPC, or peering) and the RDS security group
from step 2 allows the nodes.

PVC for Redis needs a default StorageClass with the EBS CSI driver
(`eksctl create addon --cluster simple_bank --name aws-ebs-csi-driver ...` if
`kubectl get storageclass` shows no default, or pods stay `Pending`).

## 5. Let GitHub Actions deploy (IAM user `github-ci`)
1. Create IAM user `github-ci` with permissions for ECR push, `secretsmanager:GetSecretValue`
   on `simple_bank`, and `eks:DescribeCluster`.
2. Create an access key and add GitHub repo secrets `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
3. Allow it into the cluster: `kubectl apply -f eks/aws-auth.yaml`
   (**careful:** on a cluster created by eksctl, `aws-auth` already exists and applying a
   file replaces it, which can lock out the node role. Prefer
   `eksctl create iamidentitymapping --cluster simple_bank --region ap-south-1 --arn arn:aws:iam::<ACCOUNT_ID>:user/github-ci --username github-ci --group system:masters`.)
   `system:masters` is full admin; narrow it later.

## 6. Cluster add-ons (ingress + TLS)
```
kubectl apply -f https://raw.githubusercontent.com/kubernetes/ingress-nginx/controller-v1.11.2/deploy/static/provider/aws/deploy.yaml
kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/v1.15.3/cert-manager.yaml
```
Edit the email in `eks/issuer.yaml`, then `kubectl apply -f eks/issuer.yaml`.
Get the load balancer hostname with
`kubectl get svc -n ingress-nginx ingress-nginx-controller`, and point your DNS
(CNAME) records at it: one for the REST host, one for `grpc.<domain>`.

## 7. Deploy the app (first time)
The pods need the `simple-bank-env` Secret. The pipeline creates it, but if you apply
the manifests before the first pipeline run, create it once by hand:
```
aws secretsmanager get-secret-value --secret-id simple_bank --query SecretString --output text \
  | jq -r 'to_entries|map("\(.key)=\(.value)")|.[]' > /tmp/app.env
kubectl create secret generic simple-bank-env --from-env-file=/tmp/app.env
rm /tmp/app.env
```
After changing a value in Secrets Manager, push again (or re-run the pipeline and then
`kubectl rollout restart deployment/simple-bank-api-deployment`) so pods pick it up.

The first image must exist in ECR before the Deployment can start, so push to `main`
once (or run the workflow) and let the pipeline build and push, **then**:
```
kubectl apply -f eks/redis.yaml
kubectl apply -f eks/deployment.yaml
kubectl apply -f eks/service.yaml
kubectl apply -f eks/ingress.yaml
kubectl apply -f eks/ingress-grpc.yaml   # after setting the real grpc host (and TLS)
```
Check:
```
kubectl get pods
kubectl logs deploy/simple-bank-api-deployment
```
You should see the migration finish and both servers start. After this, every push to
`main` builds a new image and `kubectl set image` rolls it out.

## Cost / teardown reminder
RDS, the EKS control plane, nodes and the load balancer all bill while they exist.
Delete in reverse order (ingress and services first so the load balancer is removed,
then cluster, then RDS) when you are done.
