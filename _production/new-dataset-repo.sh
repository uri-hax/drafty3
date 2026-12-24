#!/usr/bin/env bash
# Creates a dataset's public issue repo from drafty-research/dataset-template and fills in its name and link.
# Usage: ./new-dataset-repo.sh <name> "<label>" <table url>
#   e.g. ./new-dataset-repo.sh csprofs "CS Professors" https://<drafty site>/csprofs
# Then pass --repo drafty-research/dataset-<name> to dataset_add, or add it as issueRepo in datasets.json.
set -euo pipefail

ORG=drafty-research
TEMPLATE=$ORG/dataset-template

if [ $# -ne 3 ]; then
  echo "usage: $0 <name> \"<label>\" <table url>" >&2
  exit 1
fi
NAME=$1 LABEL=$2 URL=$3
REPO=$ORG/dataset-$NAME

if ! [[ $NAME =~ ^[a-z0-9][a-z0-9_-]*$ ]]; then
  echo "name must use lowercase letters, digits, - and _ (the same name as in datasets.json)" >&2
  exit 1
fi
if gh repo view "$REPO" >/dev/null 2>&1; then
  echo "$REPO already exists" >&2
  exit 1
fi

gh repo create "$REPO" --public --template "$TEMPLATE" \
  --description "Flags and discussion for the $LABEL table in Drafty"
gh repo edit "$REPO" --enable-issues --enable-wiki=false --enable-projects=false --homepage "$URL"

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
# a new repo made from a template can take a few seconds to be ready to clone
for _ in 1 2 3 4 5; do
  gh repo clone "$REPO" "$WORK/repo" -- --quiet 2>/dev/null && break
  sleep 3
done
cd "$WORK/repo"

# fill in this dataset's placeholders; | is the sed delimiter, so escape it and & in the values
esc() { printf '%s' "$1" | sed -e 's/[|&\\]/\\&/g'; }
find . -path ./.git -prune -o -type f -print | while read -r f; do
  sed -i.bak -e "s|{{DATASET_LABEL}}|$(esc "$LABEL")|g" -e "s|{{DATASET_NAME}}|$(esc "$NAME")|g" \
    -e "s|{{TABLE_URL}}|$(esc "$URL")|g" "$f" && rm "$f.bak"
done

if grep -rn '{{' --exclude-dir=.git . ; then
  echo "placeholders above are still unfilled: fill them in the template, then here" >&2
fi

git add -A
git commit -q -m "Fill in $LABEL"
git push -q
echo "Created https://github.com/$REPO"
