#!/bin/sh
# Run the standard Go test suite against a clean, freshly fetched origin/main worktree.
# The caller's current checkout and uncommitted changes are left untouched.
set -eu

repo_root=$(git rev-parse --show-toplevel)
cd "$repo_root"

git fetch origin main
target_commit=$(git rev-parse origin/main)
tmp_root=$(mktemp -d "${TMPDIR:-/tmp}/go-pdf-main-test.XXXXXX")
worktree="$tmp_root/worktree"

cleanup() {
    # Git refuses to remove a worktree that contains the current directory.
    # Return to the caller's checkout before unregistering and deleting it.
    cd "$repo_root" || exit 1
    git -C "$repo_root" worktree remove --force "$worktree" >/dev/null 2>&1 || true
    rm -rf "$tmp_root"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

git worktree add --detach "$worktree" "$target_commit"
printf 'Running standard tests against origin/main at %s\n' "$target_commit"
cd "$worktree"
go test ./... -json -timeout=300s
