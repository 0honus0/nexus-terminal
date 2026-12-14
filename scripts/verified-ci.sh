#!/usr/bin/env bash
# Resolve a CI run for the exact dispatch commit. Never consume pull request artifacts.
set -euo pipefail
case "$GITHUB_REF" in
    refs/heads/dev|refs/heads/main) ;;
    *) echo "Select dev or main" >&2; exit 1 ;;
esac
repo="repos/$GITHUB_REPOSITORY"
head=$(gh api "$repo/git/ref/heads/$GITHUB_REF_NAME" --jq .object.sha)
if [[ "$head" != "$GITHUB_SHA" ]]; then
    echo "Branch moved since dispatch. Select the current commit." >&2
    exit 1
fi
runs=$(gh api "$repo/actions/workflows/ci.yml/runs?branch=$GITHUB_REF_NAME&head_sha=$head&status=success")
run=$(jq -er '[.workflow_runs[] | select(
    .head_repository.full_name == env.GITHUB_REPOSITORY and
    .head_branch == env.GITHUB_REF_NAME and .head_sha == env.GITHUB_SHA and
    (.event == "push" or .event == "workflow_dispatch") and .conclusion == "success"
)] | first.id // empty' <<< "$runs") || {
    echo "Run CI successfully on $GITHUB_REF_NAME at $head before publishing." >&2
    exit 1
}
echo "run=$run" >> "$GITHUB_OUTPUT"
echo "Using CI run $run for $head"
