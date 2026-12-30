#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Replace the fixtures in evals/testdata/opengrok/ with the responses of a real
# OpenGrok that indexes evals/testdata/sample/. Needs Docker, git and jq.
#
# Every route in evals/testdata/manifest.json is requested, except those with
# an "edited" reason. The server runs without a network and is removed at the end.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../evals/testdata"

image="opengrok/docker:${OPENGROK_VERSION:-1.14.21}"
work="$(mktemp -d)"
container=""
cleanup() {
  if [ -n "$container" ]; then docker rm -f -v "$container" >/dev/null; fi
  rm -rf "$work"
}
trap cleanup EXIT

cp -R sample "$work/src"

# Give platform a history of two commits, for blame and history. The first one
# has the start of query.go only.
commit() {
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
    GIT_AUTHOR_NAME="$1" GIT_AUTHOR_EMAIL="$2" GIT_AUTHOR_DATE="$3" \
    GIT_COMMITTER_NAME="$1" GIT_COMMITTER_EMAIL="$2" GIT_COMMITTER_DATE="$3" \
    git -C "$work/src/platform" commit -q -a -m "$4"
}
git init -q -b main "$work/src/platform"
head -n 21 sample/platform/src/query.go >"$work/src/platform/src/query.go"
git -C "$work/src/platform" add .
commit "Ada Example" ada@example.com 2026-01-01T10:00:00Z "Add the billing platform"
cp sample/platform/src/query.go "$work/src/platform/src/query.go"
commit "Bo Example" bo@example.com 2026-01-02T10:00:00Z "Limit query results

Co-Authored-By: Ada Example <ada@example.com>"

# OpenGrok reports file dates, so give every file the same one.
find "$work/src" -exec env TZ=UTC touch -t 202601010000 {} +

container="$(docker create --platform linux/amd64 --network none \
  -e SYNC_PERIOD_MINUTES=0 -e NOMIRROR=1 "$image")"
docker cp -q "$work/src/." "$container:/opengrok/src"
docker start "$container" >/dev/null

# The listing needs the token that the container makes for itself. It is read
# inside the container and never leaves it.
get() {
  docker exec "$container" curl -sSf \
    -H @/opengrok/etc/webapp_api_headers "http://localhost:8080/api/v1$1"
}

echo "Waiting for $image to index the sample ..."
ready=""
for _ in $(seq 100); do
  if get /projects/indexed 2>/dev/null | jq -e 'length == 2' >/dev/null 2>&1; then
    ready=yes
    break
  fi
  sleep 3
done
if [ -z "$ready" ]; then
  docker logs --tail 20 "$container" >&2
  echo "OpenGrok did not finish indexing" >&2
  exit 1
fi

jq -r '.routes[] | select(.edited | not)
  | (.match // {}) as $match
  | (if .path == "/api/v1/search" then {projects: "platform"} + $match else $match end) as $query
  | [.fixture, (.path | ltrimstr("/api/v1")) + "?"
      + ($query | to_entries | map(.key + "=" + (.value | @uri)) | join("&"))]
  | @tsv' manifest.json >"$work/routes"

mkdir "$work/opengrok"
while IFS=$'\t' read -r fixture request; do
  echo "$request"
  # "time" is how long the search took. The only string is the index time.
  get "$request" </dev/null | jq 'if type == "object" and has("time") then .time = 1
    elif type == "string" then "2026-01-03T10:00:00.000+00:00" else . end' >"$work/$fixture"
done <"$work/routes"

# The fake backend serves file content straight from the sample.
while IFS= read -r file; do
  get "/file/content?path=$file" </dev/null | cmp - "sample/$file"
done < <(cd sample && find . -type f | sed 's|^\./||')

# Everything worked, so replace the fixtures now and not one by one.
cp "$work"/opengrok/*.json opengrok/
echo "Captured from $image"
