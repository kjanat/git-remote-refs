#!/usr/bin/env bash
set -euo pipefail

version="${1:?Expected the candidate release version}"
if [[ ! "${version}" =~ ^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$ ]]; then
  echo "Expected a stable MAJOR.MINOR.PATCH version, got ${version}" >&2
  exit 1
fi
series="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}"
patch="${BASH_REMATCH[3]}"
if [[ "${patch}" == 0 ]]; then
  echo "Skipping previous component check for v${version} (minor or major release)"
  exit 0
fi

# Select the preceding stable release in this series, even if a patch number
# was skipped. Ignore the candidate itself, newer tags and prereleases.
previous=""
tags=$(git tag --list "v${series}.*" --sort=-version:refname)
while IFS= read -r tag; do
  suffix="${tag#"v${series}."}"
  if [[ "${suffix}" =~ ^(0|[1-9][0-9]*)$ ]] && ((suffix < patch)); then
    previous="${tag}"
    break
  fi
done <<< "${tags}"
if [[ -z "${previous}" ]]; then
  echo "No preceding stable tag in v${series}.x for patch v${version}" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf -- "${work}"' EXIT
component="${work}/git-remote-refs.wasm"
git show "refs/tags/${previous}:go/git-remote-refs.wasm" >"${component}"

echo "Checking Go v${version} against the component from ${previous}"
if ! GIT_REMOTE_REFS_PREVIOUS_COMPONENT="${component}" go test -race -count=1 -run '^TestPreviousReleaseComponent$' ./go; then
  echo "Previous component check failed for ${previous} -> v${version}. If the incompatibility is intentional, use a minor release and document the migration." >&2
  exit 1
fi
