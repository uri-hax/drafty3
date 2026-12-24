# Drafty

## Drafty's Front-End is based on an Astro Project Structure

Inside of your Astro project, you'll see the following folders and files:

```text
/
├── public/
│   └── favicon.svg
├── src/
│   ├── components/
│   │   └── Card.astro
│   ├── layouts/
│   │   └── Layout.astro
│   └── pages/
│       └── index.astro
└── package.json
```

Astro looks for `.astro` or `.md` files in the `src/pages/` directory. Each page is exposed as a route based on its file name.

There's nothing special about `src/components/`, but that's where we like to put any Astro/React/Vue/Svelte/Preact components.

Any static assets, like images, can be placed in the `public/` directory.

## Front-End Commands

All commands are run from the root of the project, from a terminal:

| Command                   | Action                                           |
| :------------------------ | :----------------------------------------------- |
| `npm install`             | Installs dependencies                            |
| `npm run dev`             | Starts local dev server at `localhost:4321`      |
| `npm run build`           | Build your production site to `./dist/`          |
| `npm run preview`         | Preview your build locally, before deploying     |
| `npm run astro ...`       | Run CLI commands like `astro add`, `astro check` |
| `npm run astro -- --help` | Get help using the Astro CLI                     |


## Go Backend and Database API

For local dev:
```
cd backend/endpoints
go run .
```

For local dev the server needs its dbs in `backend/db`, see the tools below. It listens on port 8081, or `PORT`.

## Data model

Each dataset has its own SQLite db, and one shared users db knows about people across datasets. The schema
is in [backend/store/dataset.sql](backend/store/dataset.sql) and [backend/store/users.sql](backend/store/users.sql).

| Table | Holds |
| :---- | :---- |
| `User`, `Session`, `AgentKey` | People, agents, sessions (ended by 20 minutes of inactivity), and agent keys |
| `Row`, `Column` | A dataset's rows and columns. The dataset yaml defines columns |
| `CellValue` | One line per distinct value a cell has held. `active = 1` means it's in the cell now, and a multi-value cell has one active line per value |
| `ColumnCellValues` | The values a list-only column allows, enforced by the database |
| `Interaction` | Everything anyone does. `idCellValue` is the version of the cell the action involved |
| `Flag` | A question about a row, cell, or value. Each one opens a public GitHub issue |
| `Assessment` | A judgment of whether a value was correct on a date |

The csv published for the frontend is built from these tables, so the database is the source of truth for
the data. Conversations about flags live on GitHub.

People can edit anything. Agents can only raise flags.

To query across a dataset and the users db, use `ATTACH DATABASE`.

Coming from the old databases: `idUniqueID` is now `idRow` and `idSuggestionType` is now `idColumn`, with the
same numbers, so history can be followed across the two. `Suggestions` is now `CellValue`.

## Tools

Run from `backend/`:

| Command | Does |
| :------ | :--- |
| `go test ./...` | Runs the tests |
| `go run ./tools/dataset_add --csv data.csv --name name --db_dir db --users_db db/users.db [--repo owner/name]` | Adds a dataset from any CSV. The first run writes `public/datasets/name/columns.yaml` to review; the second imports the rows and adds it to `datasets.json` |
| `go run ./tools/dataset_init --db db/name.db --yaml ../public/datasets/name/columns.yaml` | Creates a new, empty dataset |
| `go run ./tools/dataset_seed --old_db copy.db --new_db db/csprofs.db --users_db db/users.db --yaml ../public/datasets/csprofs/columns.yaml` | Creates a dataset from a copy of an old db, which is only read |
| `go run ./tools/column_values --db db/name.db --users_db db/users.db --column Name --add "Value"` | Changes a list-only column's list (also `--remove`, `--file`; no change flags prints the list) |
| `go run ./tools/agent_create --users_db db/users.db --name flagger-v1` | Creates an agent key (`--revoke` turns its keys off) |
| `go run ./tools/github_sync --datasets ../datasets.json --db_root db` | Posts new flags as GitHub issues; needs `GITHUB_TOKEN` and `GITHUB_REPO` |
| `go run ./tools/metrics --db db/name.db --users_db db/users.db` | Reports visitors, conversion, contributions, new rows, and accuracy per year (`--period month`) |
| `go run ./tools/assess sample --db db/name.db --out sample.csv` | Writes a random sample to judge, then `assess import` records the judgments |

See [_production/README.md](_production/README.md) for moving production to this system.

## License

The Drafty code is under the [Apache License 2.0](LICENSE). The data in each dataset is licensed separately from the code.
