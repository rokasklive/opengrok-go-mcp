#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Replace the fixtures in evals/testdata/opengrok/ with the responses of a real
# OpenGrok that indexes evals/testdata/sample/. Needs Docker and jq.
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

# OpenGrok reports file dates, so give every file the same one.
cp -R sample "$work/src"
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
  # "time" is how long the search took.
  get "$request" </dev/null | jq 'if type == "object" and has("time") then .time = 1 else . end' >"$work/$fixture"
done <"$work/routes"

# The fake backend serves file content straight from the sample.
while IFS= read -r file; do
  get "/file/content?path=$file" </dev/null | cmp - "sample/$file"
done < <(cd sample && find . -type f | sed 's|^\./||')

# Everything worked, so replace the fixtures now and not one by one.
cp "$work"/opengrok/*.json opengrok/
echo "Captured from $image"
