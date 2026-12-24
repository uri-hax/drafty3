-- the one shared users db: the same person keeps one user and session across every dataset

CREATE TABLE IF NOT EXISTS "User" (
  idUser      INTEGER PRIMARY KEY AUTOINCREMENT,
  kind        TEXT NOT NULL DEFAULT 'human' CHECK (kind IN ('human', 'agent', 'system')),
  name        TEXT UNIQUE,         -- agents and system users only, e.g. flagger-v1, seed
  clientToken TEXT UNIQUE,         -- sha256 of the browser's random id, never returned
  createdAt   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- a session ends 20 minutes after its last interaction; end is when it expires
CREATE TABLE IF NOT EXISTS Session (
  idSession INTEGER PRIMARY KEY AUTOINCREMENT,
  idUser    INTEGER NOT NULL REFERENCES "User"(idUser),
  start     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  "end"     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS session_user ON Session(idUser, idSession);

-- an agent proves who it is with a key; only the key's sha256 is stored
CREATE TABLE IF NOT EXISTS AgentKey (
  idAgentKey INTEGER PRIMARY KEY AUTOINCREMENT,
  idUser     INTEGER NOT NULL REFERENCES "User"(idUser),
  keyHash    TEXT NOT NULL UNIQUE,
  active     INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
  createdAt  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
