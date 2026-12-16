#!/usr/bin/env bash
# Runs loadtest/load.js as a Job in the cluster and fails if its
# thresholds are not met.
#
#   test/e2e/load.sh NAMESPACE
set -euo pipefail

ns=${1:?usage: load.sh NAMESPACE}
dir=$(cd "$(dirname "$0")" && pwd)

kubectl -n "$ns" create configmap k6-script --from-file="$dir/../../loadtest/load.js" --dry-run=client -o yaml | kubectl apply -f -
kubectl -n "$ns" delete job k6 --ignore-not-found
kubectl -n "$ns" apply -f "$dir/k6-job.yaml"

result=""
for _ in $(seq 1 60); do
	if kubectl -n "$ns" wait --for=condition=complete job/k6 --timeout=0 >/dev/null 2>&1; then
		result=passed
		break
	fi
	if kubectl -n "$ns" wait --for=condition=failed job/k6 --timeout=0 >/dev/null 2>&1; then
		result=failed
		break
	fi
	sleep 5
done

kubectl -n "$ns" logs job/k6 || true
case $result in
passed) echo "load test passed" ;;
failed) echo "load test failed its thresholds" >&2; exit 1 ;;
*) echo "load test did not finish in time" >&2; exit 1 ;;
esac
