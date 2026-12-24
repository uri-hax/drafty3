#!/usr/bin/env python3
"""Converts a csprofessors MariaDB dump into the old sqlite format that backend/tools/dataset_seed reads.
The dump is only read. Only the tables the seed needs are copied, and only the published columns.
Usage: ./mariadb-to-sqlite.py <dump.sql.gz> <new.db>
"""
import gzip, os, re, sqlite3, sys

COLUMNS = {"FullName", "University", "JoinYear", "SubField", "Bachelors", "Doctorate"}
TABLES = {
    "SuggestionType": ("idSuggestionType INTEGER PRIMARY KEY, idDataType INTEGER, name TEXT", 14),
    "SuggestionTypeValues": ("idSuggestionType INTEGER, value TEXT, active INTEGER", 3),
    "UniqueId": ("idUniqueID INTEGER PRIMARY KEY, active INTEGER, notes TEXT", 3),
    "Suggestions": ("idSuggestion INTEGER PRIMARY KEY, idSuggestionType INTEGER, idUniqueID INTEGER, "
                    "idProfile INTEGER, suggestion TEXT, active INTEGER, confidence INTEGER, last_updated TEXT", 8),
}
FIELD = r"(?:NULL|-?\d+(?:\.\d+)?|'(?:[^'\\]|\\.|'')*')"
TOKEN = re.compile(FIELD, re.S)
ESC = {"n": "\n", "t": "\t", "r": "\r", "0": "\0", "b": "\b", "Z": "\x1a"}


def value(tok):
    if tok == "NULL":
        return None
    if tok[0] != "'":
        return float(tok) if "." in tok else int(tok)
    return re.sub(r"\\(.)|''", lambda m: ESC.get(m[1], m[1]) if m[1] else "'", tok[1:-1], flags=re.S)


def tuples(sql, width):
    """Yields each tuple, and fails if anything between them isn't a separator, so no row is skipped quietly."""
    row = re.compile(r"\(" + ",".join([FIELD] * width) + r"\)", re.S)
    pos = 0
    for m in row.finditer(sql):
        if sql[pos:m.start()].strip(" ,\n"):
            sys.exit(f"could not parse: {sql[pos:m.start()][:200]!r}")
        pos = m.end()
        yield [value(t) for t in TOKEN.findall(m[0][1:-1])]
    if sql[pos:].strip() != ";":
        sys.exit(f"could not parse the end: {sql[pos:][:200]!r}")


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    dump, out = sys.argv[1:]
    if os.path.exists(out):
        sys.exit(f"{out} already exists, not touching it")

    data = {name: [] for name in TABLES}
    start = re.compile(rb"INSERT INTO `(\w+)` VALUES")
    current, buf, ended = None, [], False
    with gzip.open(dump, "rb") as f:
        for line in f:
            ended = line.startswith(b"-- Dump completed") or ended
            if current is None:
                m = start.match(line)
                if not m or m[1].decode() not in TABLES:
                    continue
                current, buf = m[1].decode(), [line[m.end():]]
            else:
                buf.append(line)
            if line.rstrip().endswith(b");"):
                data[current] += tuples(b"".join(buf).decode("utf-8"), TABLES[current][1])
                current = None
    if current or not ended:
        sys.exit("the dump is cut off")

    kept = {r[0] for r in data["SuggestionType"] if r[2] in COLUMNS}
    if len(kept) != len(COLUMNS):
        sys.exit("a published column is missing from the dump")
    data["SuggestionType"] = [r[:3] for r in data["SuggestionType"] if r[0] in kept]
    data["SuggestionTypeValues"] = [r for r in data["SuggestionTypeValues"] if r[0] in kept]
    skipped = len(data["Suggestions"])
    data["Suggestions"] = [r for r in data["Suggestions"] if r[1] in kept]
    skipped -= len(data["Suggestions"])

    db = sqlite3.connect(out)
    with db:
        for name, (cols, _) in TABLES.items():
            db.execute(f"CREATE TABLE {name} ({cols})")
            if data[name]:
                db.executemany(f"INSERT INTO {name} VALUES ({','.join('?' * len(data[name][0]))})", data[name])
            print(f"{name}: {len(data[name])}")
    print(f"values skipped, in unpublished columns: {skipped}")


main()
