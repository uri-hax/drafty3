# Moving production to the rebuilt system

Do these in order. Nothing here should run until it's been tried on a copy.

**The cron job deploys whatever reaches `main`.** The new server looks for `csprofs.db` and `users.db`, so if
this code reaches `main` before those files exist on the server, the live site's backend will have no
datasets. Keep this work on a branch until step 5.

## 1. Protect the live data now

These apply to the system running today, and don't depend on the rebuild.

**Stop interactions being lost.** The old server has no busy timeout, so simultaneous writes fail with
"database is locked". [hotfix/connection-fix.patch](hotfix/connection-fix.patch) applies to the code on `main`
as of commit 5b06bb9:

```
git apply _production/hotfix/connection-fix.patch
```

Commit that alone to `main`, separately from the rebuild, and the cron job will deploy it.

**Back up off the server.** Add `BACKUP_DEST=user@host:/path` to `/etc/drafty/backend.env`, copy
`cronjobs/db-backup.sh` to the server, and run it once by hand. Then restore one copy somewhere else and open
it, since a backup isn't proven until it's been restored.

## 2. Create the conversation repo

Create a public repo, e.g. `uri-hax/drafty-data`. Create a fine-grained token limited to that repo, with
read and write access to Issues only. Add these to `/etc/drafty/backend.env`:

```
GITHUB_REPO=uri-hax/drafty-data
GITHUB_TOKEN=...
```

## 3. Try the seed on a production copy

```
sqlite3 /vol/drafty3/backend/db/drafty_new_gorm.db ".backup '/tmp/old-copy.db'"
cd backend
go run ./tools/dataset_seed --old_db /tmp/old-copy.db --new_db /tmp/csprofs.db --users_db /tmp/users.db --yaml ../public/datasets/csprofs/columns.yaml
```

If current values are missing from a list-only column's list, it reports them and stops. Add `--offlist add` to
put them on the list, or `--offlist history` to keep them as earlier values only. This is a decision about the
data, so read the report first.

Compare the result with what's published today:

```
go run csv/build_csv.go --db /tmp/csprofs.db --out /tmp/new.csv --yaml ../public/datasets/csprofs/columns.yaml
```

Single-value columns should match `public/datasets/csprofs/data.csv`, apart from rows deleted since it was built.
Multi-value columns should only gain values.

## 4. Record the launch date

The new panel and the new way of identifying people both change behaviour. Note this date, since visitor and
contribution numbers before and after it aren't directly comparable. Old contributors become new users.

## 5. Switch over

1. Stop the old server: `systemctl stop drafty-backend`. Writes stop here, so anything after this isn't lost.
2. Take the final copy, and move the original somewhere it can't be touched:
   ```
   sqlite3 /vol/drafty3/backend/db/drafty_new_gorm.db ".backup '/vol/drafty3-archive/drafty_new_gorm.db'"
   sqlite3 /vol/drafty3/backend/db/users_gorm.db ".backup '/vol/drafty3-archive/users_gorm.db'"
   chmod a-w /vol/drafty3-archive/*
   ```
   Copy the archive off the server as well.
3. Seed from the archive, with the `--offlist` choice from step 3:
   ```
   cd /vol/drafty3/backend
   go run ./tools/dataset_seed --old_db /vol/drafty3-archive/drafty_new_gorm.db --new_db db/csprofs.db --users_db db/users.db --yaml ../public/datasets/csprofs/columns.yaml
   ```
4. Merge the branch to `main` and let the cron jobs deploy, or run `_production/deploy.sh`.
5. Install the cron entries from `cronjobs/servercron`.
6. Check: the site loads, an edit saves, a flag becomes an issue, and `go run ./tools/metrics` reports the edit.

To go back: stop the server and redeploy the previous commit. The old db is untouched, but anything entered in
the new system since the switch wouldn't be in it.

## 6. Launch CS Courses

Edit `public/datasets/cscourses/columns.yaml` to match the real data, then:

```
go run ./tools/dataset_init --db db/cscourses.db --yaml ../public/datasets/cscourses/columns.yaml
```

Add values to any list-only columns with `column_values`, and set `"enabled": true` in `datasets.json`.
