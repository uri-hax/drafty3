#!/bin/bash

# exit immediately if any command fails
set -e

# root repo directory
REPO_DIR="/vol/drafty3"
BACKEND_DIR="$REPO_DIR/backend"

# make sure we're in the correct directory
cd "$REPO_DIR"

# abort if repo has local changes so we don't overwrite work in progress
if ! git diff --quiet || ! git diff --cached --quiet; then
  echo "Repo has uncommitted changes. Aborting."
  exit 1
fi

# temporary directory for the generated csvs, emptied each run
TEMP_DIR="$REPO_DIR/tmp/csv"
rm -rf "$TEMP_DIR"
mkdir -p "$TEMP_DIR"

# build a fresh csv for every enabled dataset in datasets.json
echo "Generating CSVs..."
cd "$BACKEND_DIR"
go run "$BACKEND_DIR/csv/build_csv.go" --datasets "$REPO_DIR/datasets.json" --db_root "$BACKEND_DIR/db" --out_dir "$TEMP_DIR" --yaml_dir "$REPO_DIR/public" --users_db "$BACKEND_DIR/db/users.db"
# local
# go run build_csv.go --db ../db/csprofs.db --out csprofs.csv --yaml ../../public/datasets/csprofs/columns.yaml
cd "$REPO_DIR"

# make sure at least one csv was actually created (each dataset's files are in public/datasets/<name>/)
if [ -z "$(find "$TEMP_DIR" -name '*.csv' -print -quit)" ]; then
  echo "No CSVs were created. Aborting."
  exit 1
fi

# copy over each csv the frontend uses if it changed and stage it, keeping its folder under public/
CHANGED=0
while IFS= read -r TEMP_CSV; do
  REL_PATH="${TEMP_CSV#"$TEMP_DIR"/}"
  CURRENT_CSV="$REPO_DIR/public/$REL_PATH"

  if [ -f "$CURRENT_CSV" ] && cmp -s "$TEMP_CSV" "$CURRENT_CSV"; then
    echo "$REL_PATH unchanged."
    continue
  fi

  mkdir -p "$(dirname "$CURRENT_CSV")"
  cp "$TEMP_CSV" "$CURRENT_CSV"
  git add "$CURRENT_CSV"
  echo "$REL_PATH updated."
  CHANGED=1
done < <(find "$TEMP_DIR" -name '*.csv' | sort)

# clean up temp files
rm -rf "$TEMP_DIR"

# nothing to commit if no csv changed
if [ "$CHANGED" -eq 0 ]; then
  echo "CSVs unchanged. Exiting."
  exit 0
fi

# commit and push so github updates the frontend
git commit -m "Update generated CSVs"
git push origin main

echo "Frontend CSVs updated successfully."
