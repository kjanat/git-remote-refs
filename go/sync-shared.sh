#!/usr/bin/env bash
# Keep the published component module self-contained, including outside go.work.
set -euo pipefail
cd "$(dirname "$0")"

sync_source() {
	local source=$1 target=$2
	{
		echo "// Code generated from $source by sync-shared.sh; DO NOT EDIT."
		echo
		sed '1s/^package smarthttpsession$/package gitremoterefs/' "$source"
	} >"$target"
}

sync_source ../internal/smarthttpsession/object_batch.go object_batch.go
sync_source ../internal/smarthttpsession/response.go response.go
for file in client_test.go session_test.go fetch_test.go large_pack_benchmark_test.go; do
	sync_source "../$file" "$file"
done
