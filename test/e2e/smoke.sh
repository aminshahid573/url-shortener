#!/usr/bin/env bash
# Exercises a running deployment through its public API: health, create,
# redirect, split links, statistics, update and delete.
#
#   test/e2e/smoke.sh http://localhost:8080
set -euo pipefail

base=${1:?usage: smoke.sh BASE_URL}
run=$(date +%s)

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# request METHOD PATH [BODY] prints the status code and leaves the body in $body.
request() {
	local method=$1 path=$2 data=${3:-}
	local args=(-sS -o /tmp/smoke-body -w '%{http_code}' -X "$method")
	if [[ -n $data ]]; then
		args+=(-H 'Content-Type: application/json' --data "$data")
	fi
	status=$(curl "${args[@]}" "$base$path")
	body=$(cat /tmp/smoke-body)
}

expect() {
	local want=$1 what=$2
	[[ $status == "$want" ]] || fail "$what: got $status, want $want: $body"
	echo "ok   $what"
}

request GET /healthz
expect 200 "liveness"
request GET /readyz
expect 200 "readiness"
jq -e '.checks.postgres == "ok" and .checks.redis == "ok"' <<<"$body" >/dev/null || fail "readiness checks: $body"

code="e2e-$run"
request POST /api/v1/links "{\"url\":\"https://example.com/$run\",\"alias\":\"$code\"}"
expect 201 "create link"

location=$(curl -sS -o /dev/null -w '%{redirect_url}' -A "smoke/1" "$base/$code")
[[ $location == "https://example.com/$run" ]] || fail "redirect went to '$location'"
echo "ok   redirect"

request POST /api/v1/links "{\"url\":\"https://example.com/$run\",\"alias\":\"$code\"}"
expect 409 "duplicate alias is rejected"
request GET /does-not-exist
expect 404 "unknown code"

split="ab-$run"
request POST /api/v1/links "{\"alias\":\"$split\",\"variants\":[{\"url\":\"https://a.example/$run\"},{\"url\":\"https://b.example/$run\"}]}"
expect 201 "create split link"
seen=$(for i in $(seq 1 30); do curl -sS -o /dev/null -w '%{redirect_url}\n' -A "visitor/$i" "$base/$split"; done | sort -u | wc -l)
[[ $seen -eq 2 ]] || fail "split link used $seen destinations, want 2"
echo "ok   split link sends traffic to both variants"

# Clicks reach the database through the Redis stream, so give them a moment.
for _ in $(seq 1 30); do
	request GET "/api/v1/links/$split/stats?days=1"
	total=$(jq -r '.total_clicks' <<<"$body")
	[[ $total -ge 30 ]] && break
	sleep 1
done
expect 200 "split link stats"
[[ $total -eq 30 ]] || fail "split link counted $total clicks, want 30"
jq -e '([.variants[].clicks] | add) == 30 and (.daily[-1].visitors // 0) == 30' <<<"$body" >/dev/null || fail "variant and visitor counts: $body"
echo "ok   clicks, variants and unique visitors are counted"

request PATCH "/api/v1/links/$code" '{"url":"https://example.org/changed"}'
expect 200 "update link"
location=$(curl -sS -o /dev/null -w '%{redirect_url}' "$base/$code")
[[ $location == "https://example.org/changed" ]] || fail "redirect after update went to '$location'"
echo "ok   redirect follows the update"

request DELETE "/api/v1/links/$code"
expect 204 "delete link"
request GET "/$code"
expect 404 "deleted link no longer redirects"

echo "all checks passed"
