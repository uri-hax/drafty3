-- one of these per tabular dataset. idSession points at Session in the users db, which sqlite can't
-- enforce across files, so the server is responsible for keeping it correct.

CREATE TABLE IF NOT EXISTS "Row" (
  idRow     INTEGER PRIMARY KEY AUTOINCREMENT,
  active    INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),  -- 0 = deleted
  createdAt TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- the dataset yaml defines columns; they're synced into this table
CREATE TABLE IF NOT EXISTS "Column" (
  idColumn     INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL UNIQUE,
  isMultiValue INTEGER NOT NULL DEFAULT 0 CHECK (isMultiValue IN (0, 1)),
  isListOnly   INTEGER NOT NULL DEFAULT 0 CHECK (isListOnly IN (0, 1)),   -- values must be in ColumnCellValues
  publicIssues INTEGER NOT NULL DEFAULT 1 CHECK (publicIssues IN (0, 1)), -- 0 = flags never become public issues
  active       INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))        -- 0 = retired, history is kept
);

-- the values a list-only column allows. active = 0 means no longer selectable; cells that already
-- hold the value keep it, but it can't be chosen or restored
CREATE TABLE IF NOT EXISTS ColumnCellValues (
  idColumn INTEGER NOT NULL REFERENCES "Column"(idColumn),
  value    TEXT NOT NULL,
  active   INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
  PRIMARY KEY (idColumn, value)
);

-- one line per distinct value a cell has ever held; active = 1 means it's in the cell now.
-- Switching back to an old value reactivates its line, and Interaction keeps the timeline.
-- A multi-value cell has one active line per value.
CREATE TABLE IF NOT EXISTS CellValue (
  idCellValue  INTEGER PRIMARY KEY AUTOINCREMENT,
  idRow        INTEGER NOT NULL REFERENCES "Row"(idRow),
  idColumn     INTEGER NOT NULL REFERENCES "Column"(idColumn),
  value        TEXT NOT NULL CHECK (value <> ''),
  active       INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),
  isMultiValue INTEGER NOT NULL DEFAULT 0 CHECK (isMultiValue IN (0, 1)),  -- copy of the column's, for the index below
  idSession    INTEGER NOT NULL,  -- who first entered this value
  createdAt    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  UNIQUE (idRow, idColumn, value)
);

-- a single-value cell never has two current values
CREATE UNIQUE INDEX IF NOT EXISTS one_active_value_per_cell
  ON CellValue(idRow, idColumn) WHERE active = 1 AND isMultiValue = 0;
CREATE INDEX IF NOT EXISTS cellvalue_active ON CellValue(active, idRow, idColumn);

-- everything anyone does: seed, visit, click, search, sort, edit, row_add, row_delete, flag_raise,
-- list_change. A new type needs no schema change. idCellValue is the version of the cell the action
-- involved: edit and row_add created or reactivated it, click looked at it, a removal took it away.
CREATE TABLE IF NOT EXISTS Interaction (
  idInteraction INTEGER PRIMARY KEY AUTOINCREMENT,
  idSession     INTEGER NOT NULL,
  timestamp     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  type          TEXT NOT NULL,
  idRow         INTEGER REFERENCES "Row"(idRow),
  idColumn      INTEGER REFERENCES "Column"(idColumn),
  idCellValue   INTEGER REFERENCES CellValue(idCellValue),
  details       TEXT CHECK (details IS NULL OR json_valid(details))
);

CREATE INDEX IF NOT EXISTS interaction_session ON Interaction(idSession);
CREATE INDEX IF NOT EXISTS interaction_type_time ON Interaction(type, timestamp);
CREATE INDEX IF NOT EXISTS interaction_cell ON Interaction(idRow, idColumn);
CREATE INDEX IF NOT EXISTS interaction_value ON Interaction(idCellValue, type);

-- a question about a row (idColumn empty), a cell, or one value in a cell. Raising one opens a public
-- github issue; the conversation and whether it's finished live there
CREATE TABLE IF NOT EXISTS Flag (
  idFlag         INTEGER PRIMARY KEY AUTOINCREMENT,
  idInteraction  INTEGER NOT NULL REFERENCES Interaction(idInteraction),  -- who raised it, and when
  idRow          INTEGER NOT NULL REFERENCES "Row"(idRow),
  idColumn       INTEGER REFERENCES "Column"(idColumn),
  idCellValue    INTEGER REFERENCES CellValue(idCellValue),               -- the value flagged
  reason         TEXT NOT NULL CHECK (reason <> ''),
  source         TEXT,
  suggestedValue TEXT,            -- plain text, never becomes a value by itself
  reviewer       TEXT CHECK (reviewer IN ('human', 'ai', 'either')),  -- who the flagger asked to review it; empty on flags from before the choice existed
  githubIssue    INTEGER
);

CREATE INDEX IF NOT EXISTS flag_cell ON Flag(idRow, idColumn);
CREATE INDEX IF NOT EXISTS flag_unposted ON Flag(githubIssue) WHERE githubIssue IS NULL;

-- a judgment of whether a value was correct on a date. Judging the old and new value of an edit tells
-- a mistake being corrected apart from the world changing
CREATE TABLE IF NOT EXISTS Assessment (
  idAssessment INTEGER PRIMARY KEY AUTOINCREMENT,
  idCellValue  INTEGER NOT NULL REFERENCES CellValue(idCellValue),
  asOf         TEXT NOT NULL,
  isCorrect    INTEGER CHECK (isCorrect IN (0, 1)),  -- empty = couldn't tell
  idSession    INTEGER NOT NULL,                     -- who judged it
  createdAt    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS assessment_value ON Assessment(idCellValue);

-- the database, not just the server, refuses a current value that isn't on a list-only column's list.
-- Inactive lines may hold anything, so history from before a list existed can be kept.
CREATE TRIGGER IF NOT EXISTS list_only_insert BEFORE INSERT ON CellValue
WHEN NEW.active = 1
 AND (SELECT isListOnly FROM "Column" WHERE idColumn = NEW.idColumn) = 1
 AND NOT EXISTS (SELECT 1 FROM ColumnCellValues v
                 WHERE v.idColumn = NEW.idColumn AND v.value = NEW.value AND v.active = 1)
BEGIN SELECT RAISE(ABORT, 'value is not allowed for this column'); END;

-- turning a line off, or leaving it off, is always allowed; a line that stays active and keeps its
-- value is also fine, so taking a value off the list doesn't freeze the cells that hold it
CREATE TRIGGER IF NOT EXISTS list_only_update BEFORE UPDATE ON CellValue
WHEN NEW.active = 1
 AND (OLD.active = 0 OR OLD.value <> NEW.value OR OLD.idColumn <> NEW.idColumn)
 AND (SELECT isListOnly FROM "Column" WHERE idColumn = NEW.idColumn) = 1
 AND NOT EXISTS (SELECT 1 FROM ColumnCellValues v
                 WHERE v.idColumn = NEW.idColumn AND v.value = NEW.value AND v.active = 1)
BEGIN SELECT RAISE(ABORT, 'value is not allowed for this column'); END;

-- the copied isMultiValue must match the column, or the one-value rule above wouldn't protect the cell
CREATE TRIGGER IF NOT EXISTS multi_value_matches_column BEFORE INSERT ON CellValue
WHEN NEW.isMultiValue <> (SELECT isMultiValue FROM "Column" WHERE idColumn = NEW.idColumn)
BEGIN SELECT RAISE(ABORT, 'isMultiValue does not match the column'); END;
