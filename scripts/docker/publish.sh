#!/usr/bin/env bash
set -euo pipefail
[[ "$GITHUB_EVENT_NAME" == workflow_dispatch && "$CI_RUN" =~ ^[0-9]+$ ]]
version=$(jq -er .version package.json)
[[ "$version" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
sdk="$1/nexus-terminal-sdk/nexus-terminal-$version.tgz"
[[ -s "$sdk" ]]
case "$GITHUB_REF" in
    refs/heads/dev) channel=dev; version="$version-dev.$CI_RUN"; prerelease=true ;;
    refs/heads/main) channel=latest; prerelease=false ;;
    *) exit 1 ;;
esac
tag="v$version"
image="ghcr.io/${GITHUB_REPOSITORY,,}"
declare -A sources
for arch in amd64 arm64; do
    dir="$1/nexus-terminal-linux-$arch"
    tar xf "$dir/image.tar" -C "$dir"
    archive="oci:$dir"
    config=$(skopeo inspect --override-arch "$arch" --config "$archive")
    jq -e --arg arch "$arch" '.os == "linux" and .architecture == $arch and
        .config.Labels["org.opencontainers.image.revision"] == env.GITHUB_SHA' <<< "$config" >/dev/null
    digest=$(skopeo inspect --raw "$archive" | skopeo manifest-digest /dev/stdin)
    sources[$arch]="$image@$digest"
done

# A retry can finish the same release, but cannot repoint a tag or replace an SDK.
ref=$(git ls-remote --refs origin "refs/tags/$tag")
if [[ -n "$ref" ]]; then
    [[ "${ref%%[[:space:]]*}" == "$GITHUB_SHA" ]] || { echo "Tag conflict: $tag" >&2; exit 1; }
else
    gh api "repos/$GITHUB_REPOSITORY/git/refs" -f ref="refs/tags/$tag" -f sha="$GITHUB_SHA"
fi
if ! gh release view "$tag" >/dev/null 2>&1; then
    gh release create "$tag" --verify-tag --draft --prerelease="$prerelease" --generate-notes
fi
if ! gh release view "$tag" --json assets --jq '.assets[].name' | grep -Fxq "${sdk##*/}"; then
    [[ "$(gh release view "$tag" --json isDraft --jq .isDraft)" == true ]]
    gh release upload "$tag" "$sdk"
fi
gh release download "$tag" --pattern "${sdk##*/}" --output - | cmp - "$sdk"

# Push by digest so the only public tags point to the full, attested index.
for arch in amd64 arm64; do
    skopeo copy --all --preserve-digests "oci:$1/nexus-terminal-linux-$arch" "docker://${sources[$arch]}"
done
[[ "$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/$GITHUB_REF_NAME" --jq .object.sha)" == "$GITHUB_SHA" ]]
docker buildx imagetools create -t "$image:$version" -t "$image:sha-$GITHUB_SHA" -t "$image:$channel" "${sources[amd64]}" "${sources[arm64]}"
gh release edit "$tag" --draft=false --prerelease="$prerelease"
