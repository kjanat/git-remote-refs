#!/usr/bin/env bash
set -euo pipefail

: "${version:?The release version is required}"
name=git-remote-refs
spec="${name}@${version}"
archive="${PWD}/packages/${name}-${version}.tgz"
digest=$(sha512sum "${archive}" | cut -d ' ' -f 1)
integrity="sha512-$(openssl dgst -sha512 -binary "${archive}" | openssl base64 -A)"
work=$(mktemp -d)
trap 'rm -rf -- "${work}"' EXIT
cd "${work}"

# A fresh, unauthenticated consumer must be able to fetch this exact release.
export npm_config_registry=https://registry.npmjs.org/
export npm_config_userconfig=/dev/null
export npm_config_cache="${work}/cache"
export npm_config_fetch_retries=0
export npm_config_fetch_timeout=30000
export npm_config_prefer_online=true
echo '{"private":true}' >package.json

for attempt in {1..30}; do
	if ((attempt > 1)); then
		echo "Waiting for npm to serve ${spec} with signed provenance (attempt ${attempt}/30)"
		sleep 15
	fi
	npm install --ignore-scripts --omit=optional --no-audit --no-fund --save-exact "${spec}" || continue
	if ! jq -e --arg name "${name}" --arg integrity "${integrity}" '.packages["node_modules/" + $name].integrity == $integrity' package-lock.json >/dev/null; then
		echo "::error::The public ${spec} tarball differs from the tested archive"
		exit 1
	fi

	npm audit signatures --json --include-attestations >audit.json || {
		jq '.error // {invalid, missing}' audit.json >&2
		if jq -e '.invalid | length > 0' audit.json >/dev/null; then exit 1; fi
		continue
	}
	if jq -e --arg spec "${spec}" --arg digest "${digest}" '
    .verified[] | select("\(.name)@\(.version)" == $spec)
    | .attestationBundles[] | select(.predicateType == "https://slsa.dev/provenance/v1")
    | .bundle.dsseEnvelope.payload | @base64d | fromjson
    | .subject[] | select(.name == "pkg:npm/" + $spec and .digest.sha512 == $digest)
  ' audit.json >/dev/null; then
		echo "Verified ${spec} against the tested archive and signed npm provenance"
		exit 0
	fi
done

echo "::error::Timed out waiting for a verified public download of ${spec}"
exit 1
