#!/bin/bash

# exit immediately if any command fails
set -e

# root repo directory
REPO_DIR="/vol/drafty3"
BACKEND_DIR="$REPO_DIR/backend"

# GITHUB_TOKEN and GITHUB_REPO live here, outside git
set -a
source /etc/drafty/backend.env
set +a

# posts flags that don't have an issue yet; if github is down they wait for the next run
cd "$BACKEND_DIR"
go run ./tools/github_sync --datasets "$REPO_DIR/datasets.json" --db_root "$BACKEND_DIR/db"
