#!/usr/bin/env bash
# Fill a new, empty public GitHub repository with the invented project the
# README's Claude walk is recorded on, then file its issues and its pull
# request through antler, each write asking the person. Usage:
#   dev/demo/seed.sh REPO CRED
#   dev/demo/seed.sh --print REPO CRED   (print the commands in order, run none)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
. "$HERE/env.sh"

print_only=0
if [ "${1:-}" = "--print" ]; then
  print_only=1
  shift
fi
[ "$#" -eq 2 ] || { echo "usage: seed.sh [--print] REPO CRED" >&2; exit 2; }
repo="$1"; cred="$2"

demo_check_args "$repo" "$cred" || exit 2

owner="${repo%%/*}"
name="${repo##*/}"
url="https://github.com/$repo.git"
content="$HERE/content.json"
# The commits go to a public repository: they carry the owner's GitHub no-reply
# identity, never the person's own git name or e-mail address.
ident=(-c "user.name=$owner" -c "user.email=$owner@users.noreply.github.com")

# cget FIELD...: one value of content.json, a key or a list index per argument.
cget() {
  python3 -c '
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    v = json.load(f)
for k in sys.argv[2:]:
    v = v[int(k)] if isinstance(v, list) else v[k]
print(str(v).lower() if isinstance(v, bool) else v)
' "$content" "$@"
}

branch="$(cget branch)"
commit_msg="$(cget commit)"
pr_commit_msg="$(cget prCommit)"
pr_title="$(cget pr title)"
pr_desc="$(cget pr description)"
n_issues="$(python3 -c '
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    print(len(json.load(f)["issues"]))
' "$content")"

if [ "$print_only" = 1 ]; then
  echo "# antler lines run under dev/demo's isolated environment; do not copy them into your own shell"
  echo "git ls-remote --heads $url   (any output: refuse, the repository is not empty)"
  echo "git init -b main"
  echo "cp -R $HERE/project/main/. ."
  echo "git add -A && git ${ident[*]} commit -m $(printf '%q' "$commit_msg")"
  echo "git remote add origin $url"
  echo "git push origin main"
  echo "git switch -c $branch"
  echo "cp -R $HERE/project/add-tip/. ."
  echo "git add -A && git ${ident[*]} commit -m $(printf '%q' "$pr_commit_msg")"
  echo "git push origin $branch"
  i=0
  while [ "$i" -lt "$n_issues" ]; do
    line="antler issue create --project $repo --summary $(printf '%q' "$(cget issues "$i" summary)") --description $(printf '%q' "$(cget issues "$i" description)")"
    if [ "$(cget issues "$i" assignToOwner)" = "true" ]; then
      line="$line --assignee $owner"
    fi
    echo "$line"
    i=$((i + 1))
  done
  echo "antler pr create --project $owner --repo $name --from $branch --to main --title $(printf '%q' "$pr_title") --description $(printf '%q' "$pr_desc")"
  exit 0
fi

demo_check_binary "$DEMO_CHECKOUT/bin/antler" "$DEMO_CHECKOUT/.claude-plugin/plugin.json" || exit 1

if ! heads="$(git ls-remote --heads "$url")"; then
  echo "demo: could not list $url; the repository must exist and be reachable" >&2
  exit 1
fi
if [ -n "$heads" ]; then
  echo "demo: $repo is not empty: seed only a new, empty repository" >&2
  exit 1
fi

# Before anything is overridden: moving ANTLER_CONFIG moves the vault with it.
vault="$(demo_real_vault)"

tree="$(mktemp -d)"
tree="$(cd "$tree" && pwd)"
demo_tree_init "$tree" "$repo" "$cred"

# git runs under the person's own environment, so their git credentials push.
seed="$tree/seed"
mkdir -p "$seed"
cd "$seed"
git init -b main
cp -R "$HERE/project/main/." .
git add -A
git "${ident[@]}" commit -m "$commit_msg"
git remote add origin "$url"
git push origin main
git switch -c "$branch"
cp -R "$HERE/project/add-tip/." .
git add -A
git "${ident[@]}" commit -m "$pr_commit_msg"
git push origin "$branch"

# One plain antler line per write, so each asks the person. Never --yes. The
# descriptions are invented public text, passed as arguments: antler's
# confirmation refuses unless stdin is a terminal, so nothing is piped in.
i=0
while [ "$i" -lt "$n_issues" ]; do
  summary="$(cget issues "$i" summary)"
  desc="$(cget issues "$i" description)"
  if [ "$(cget issues "$i" assignToOwner)" = "true" ]; then
    demo_run "$tree" "$vault" antler issue create --project "$repo" --summary "$summary" --description "$desc" --assignee "$owner"
  else
    demo_run "$tree" "$vault" antler issue create --project "$repo" --summary "$summary" --description "$desc"
  fi
  i=$((i + 1))
done
demo_run "$tree" "$vault" antler pr create --project "$owner" --repo "$name" --from "$branch" --to main --title "$pr_title" --description "$pr_desc"

echo "demo: seeded $repo (working files in $tree)"
