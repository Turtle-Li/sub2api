#!/usr/bin/env bash
set -euo pipefail

usage() { printf 'Usage: %s [--dry-run] [--train-rerere [N]]\n' "$0"; }
train=false
dry_run=false
limit=20
while (($#)); do
    case "$1" in
        --train-rerere)
            train=true
            if [[ ${2:-} =~ ^[1-9][0-9]*$ ]]; then limit="$2"; shift; fi ;;
        --dry-run) dry_run=true ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
    shift
done

root="$(git rev-parse --show-toplevel)"
cd "$root"
if "$train" && [[ -n $(git status --porcelain --untracked-files=all) ]]; then
    printf 'Training requires a clean worktree.\n' >&2
    exit 1
fi
driver='"./scripts/fork/merge-generated-driver.sh" %O %A %B %P %L'
if "$dry_run"; then
    printf 'Would install local rerere and generated merge driver settings.\n'
    if "$train"; then printf 'Would replay up to %s first-parent merges.\n' "$limit"; fi
    exit 0
fi
git config --local rerere.enabled true
git config --local rerere.autoupdate false
git config --local merge.fork-generated.name 'Fork generated code driver (resolve via make regen)'
git config --local merge.fork-generated.driver "$driver"
if ! "$train"; then exit 0; fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/fork rerere.XXXXXX")"
worktree="$tmp/worktree"
cleanup() {
    if [[ -e "$worktree/.git" ]]; then
        git -c core.hooksPath=/dev/null worktree remove --force "$worktree" || return
    fi
    rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
git -c core.hooksPath=/dev/null worktree add --detach "$worktree" HEAD
replay_git() { git -C "$worktree" -c core.hooksPath=/dev/null "$@"; }

merges="$(git log --merges --first-parent -n "$limit" --format='%H %P')"
while read -r merge p1 p2 extra; do
    if [[ -z $p2 || -n $extra ]]; then continue; fi
    # The merge strategy handles multiple best bases; do not pass an arbitrary single base.
    bases="$(git merge-base --all "$p1" "$p2")"
    printf 'Replaying %s with %s merge base(s)\n' "$merge" "$(printf '%s\n' "$bases" | wc -l | tr -d ' ')"
    replay_git checkout --detach --quiet "$p1"
    rc=0
    replay_git merge --no-commit --no-ff "$p2" || rc=$?
    if ((rc != 0)); then
        if ((rc != 1)) || [[ -z $(replay_git ls-files -u) ]]; then exit "$rc"; fi
        # The original merge is the source of truth, including resolved deletions.
        replay_git diff --name-only --diff-filter=U -z > "$tmp/conflicts"
        replay_git --literal-pathspecs restore --source="$merge" --worktree --pathspec-from-file="$tmp/conflicts" --pathspec-file-nul
        replay_git rerere
        rm -f -- "$tmp/conflicts"
    fi
    if replay_git rev-parse -q --verify MERGE_HEAD >/dev/null; then
        replay_git merge --quit
        replay_git reset --hard --quiet "$p1"
    fi
done <<< "$merges"
