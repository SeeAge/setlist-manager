#!/usr/bin/env python3
"""
Imports the Songbase, a repertoire kept in a Google Sheet with German column names, into the SQLite database.

Usage:
    python3 import_songbase.py --xlsx "Songbase.xlsx" --db setlist.sqlite [--band "My Band"] [--replace]

The input is the Excel export of the Songbase (File > Download > .xlsx).
The database is created with schema.sql (same folder).
At the end a report is printed: works with several versions, unknown values,
skipped rows. Please check it, the grouping is a heuristic.

Needs: Python 3.10+, openpyxl
"""
from __future__ import annotations

import argparse
import datetime as dt
import re
import sqlite3
import sys
from collections import defaultdict
from pathlib import Path

import openpyxl

# --- Columns of the table "Songbase" (heading in row 1), found by name, not position. ---
COL = {
    "artist": "Interpret",
    "title": "Titel",
    "singer1": "1. Sänger", "singer2": "2. Sänger",
    "pitch1": "1. TonL", "pitch2": "2. TonL",
    "git1": "1.Git", "git2": "2. Git",
    "key1": "1. Tonart", "key2": "2. Tonart",
    "bass1": "1. Bass", "bass2": "2. Bass",
    "note1": "1. Ton- vorgabe", "note2": "2. Ton- vorgabe",
    "duration": "Länge",
    "solos": "Solos / Weitere Infos",
    "light": "Bühnenlicht",
    "mp3": "Mp3 Link",
    "genre": "Genre",
    "bpm": "BPM",
    "comment": "Kommentar",
    "start": "Start",
    "lyrics": "Lyrics File",
    "year": "Jahr",
}
FIRST_READINESS_HEADER = "Jahr"  # all columns to the right of it are people (substitutes)

EMPTY = {None, "", "-", " "}
SPECIAL_SINGERS = {"Alle": "all", "?": "unknown", "-": "none", "Comment": "none"}
READINESS = {"Ja": "yes", "Nein": "no", "Mit Vorbereitung": "prep"}
SUBSTITUTE_ROLE = {
    "Aushilfe Drums": "drums", "Aushilfe Bass": "bass", "Aushilfe Guitar": "guitar",
    "Aushilfe Keys": "keys", "Aushilfe Vocal (M)": "vocal_m", "Aushilfe Vocal (F)": "vocal_f",
}
SECTION_KINDS = {"Zugabe": "encore", "Reserve": "reserve", "Heute nicht": "excluded"}

VARIANT_RE = re.compile(r"^(?P<base>.*?)\s*\((?P<label>[^)]*)\)\s*$")
TRAILING_NUM_RE = re.compile(r"^(?P<base>.*?)\s+(?P<num>\d)$")
# "Hallelujah 2 (Alle)" = workaround to get the same song into a setlist twice.
# In the app a version may occur several times -> the duplicate is left out.
DUPLICATE_RE = re.compile(r"^(?P<base>.*?)\s+\d(?P<suffix>(\s*\([^)]*\))?)$")


def norm_header(h) -> str:
    return re.sub(r"\s+", " ", str(h or "")).strip()


def clean(v):
    if isinstance(v, str):
        v = v.strip()
    return None if v in EMPTY else v


def to_seconds(v) -> int | None:
    if isinstance(v, dt.time):
        return v.hour * 3600 + v.minute * 60 + v.second
    if isinstance(v, dt.timedelta):
        return int(v.total_seconds())
    if isinstance(v, (int, float)):  # Excel fraction of a day
        return round(v * 86400)
    if isinstance(v, str) and re.fullmatch(r"\d{1,2}:\d{2}(:\d{2})?", v.strip()):
        parts = [int(p) for p in v.strip().split(":")]
        return parts[0] * 60 + parts[1] if len(parts) == 2 else parts[0] * 3600 + parts[1] * 60 + parts[2]
    return None


def to_number(v):
    v = clean(v)
    if v is None:
        return None
    try:
        return float(v)
    except (TypeError, ValueError):
        return None


def split_title(stage_title: str) -> tuple[str, str | None]:
    """'Angels (L)' -> ('Angels', 'L');  'Hallelujah 2 (Alle)' -> ('Hallelujah', '2 Alle')."""
    base, label = stage_title, None
    m = VARIANT_RE.match(base)
    if m:
        base, label = m["base"], m["label"]
    m = TRAILING_NUM_RE.match(base)
    if m:  # a digit at the end is not part of the title of the work
        base = m["base"]
        label = f"{m['num']} {label}".strip() if label else m["num"]
    return base.strip(), label


class Importer:
    def __init__(self, wb, con: sqlite3.Connection, band: str | None = None):
        self.wb = wb
        self.con = con
        self.band = band
        self.persons: dict[str, int] = {}
        self.report: dict[str, list] = defaultdict(list)

    # ---------- people ----------
    def person(self, name: str, is_member: int | None = None) -> int:
        name = name.strip()
        if name in self.persons:
            if is_member == 0:
                self.con.execute("UPDATE person SET is_member=0 WHERE id=?", (self.persons[name],))
            return self.persons[name]
        cur = self.con.execute(
            "INSERT INTO person(name, is_member) VALUES (?, ?)",
            (name, 1 if is_member is None else is_member))
        self.persons[name] = cur.lastrowid
        return cur.lastrowid

    def import_persons(self):
        # Singers of the band from tab "Auswahl", column "Sänger" (plain text only, no formulas)
        if "Auswahl" in self.wb.sheetnames:
            ws = self.wb["Auswahl"]
            for (val,) in ws.iter_rows(min_row=2, max_col=1, values_only=True):
                if isinstance(val, str) and val.strip() and not val.startswith("=") \
                        and "&" not in val and val not in SPECIAL_SINGERS:
                    pid = self.person(val, 1)
                    self.con.execute("INSERT OR IGNORE INTO person_role VALUES (?, 'other')", (pid,))
                    # vocal range not in the sheet -> role 'other', to be corrected in the app
        # Substitutes with their instrument from tab "Aushilfen"
        if "Aushilfen" in self.wb.sheetnames:
            rows = list(self.wb["Aushilfen"].iter_rows(values_only=True))
            header = [norm_header(h) for h in rows[0]]
            for row in rows[1:]:
                for h, val in zip(header, row):
                    val = clean(val)
                    if val and h in SUBSTITUTE_ROLE:
                        pid = self.person(val, 0)
                        self.con.execute("INSERT OR IGNORE INTO person_role VALUES (?, ?)",
                                         (pid, SUBSTITUTE_ROLE[h]))

    # ---------- Songbase ----------
    def import_songbase(self):
        ws = self.wb["Songbase"]
        rows = list(ws.iter_rows(values_only=True))
        header = [norm_header(h) for h in rows[0]]
        idx = {}
        for key, name in COL.items():
            if name not in header:
                sys.exit(f"Column '{name}' is missing in the Songbase - has the layout of the sheet changed?")
            idx[key] = header.index(name)
        readiness_cols = [(i, h) for i, h in enumerate(header)
                          if i > header.index(FIRST_READINESS_HEADER) and h
                          and not re.fullmatch(r"Aushilfe \d+", h)]   # ignore placeholder columns

        def get(row, key):
            i = idx[key]
            return row[i] if i < len(row) else None

        all_titles = {str(clean(r[idx["title"]])) for r in rows[1:] if clean(r[idx["title"]])}
        lyrics_owner = defaultdict(set)   # (artist, lyrics file) -> titles, to find abbreviated duplicates
        for r in rows[1:]:
            if clean(r[idx["artist"]]) and clean(r[idx["lyrics"]]) and clean(r[idx["title"]]):
                lyrics_owner[(r[idx["artist"]], r[idx["lyrics"]])].add(str(r[idx["title"]]))
        songs: dict[tuple, int] = {}
        variants = defaultdict(list)
        for rownum, row in enumerate(rows[1:], start=2):
            title = clean(get(row, "title"))
            if title is None or isinstance(title, (int, float)) or title == "*":
                continue  # empty/placeholder rows ("1".."6", "*")
            title = str(title)
            artist = clean(get(row, "artist"))
            m = DUPLICATE_RE.match(title)
            if m:
                original = f"{m['base']}{m['suffix']}"
                if original not in all_titles:  # abbreviated title: same lyrics file, no "2" in the title
                    others = [t for t in lyrics_owner.get((artist, get(row, "lyrics")), ())
                              if t != title and not DUPLICATE_RE.match(t)]
                    original = others[0] if len(others) == 1 else None
                if original:
                    self.report["Duplicates left out"].append(f"{title} (= {original})")
                    continue
            if title.startswith("!"):
                kind = "pause" if title.lower().startswith("!pause") else "filler"
                base, label = title, None
            else:
                if artist is None:
                    self.report["Rows without artist skipped"].append(f"{rownum}: {title}")
                    continue
                kind = "medley" if str(artist).lower() == "medley" else "song"
                base, label = split_title(title)

            key = (artist, base)
            if key not in songs:
                songs[key] = self.con.execute(
                    """INSERT INTO song(kind, artist, title, year, genre, bpm, is_own_work, gema_relevant)
                       VALUES (?,?,?,?,?,?,?,?)""",
                    (kind, artist, base,
                     int(y) if (y := to_number(get(row, "year"))) else None,
                     None if clean(get(row, "genre")) in (None, "Comment") else clean(get(row, "genre")),
                     to_number(get(row, "bpm")),
                     1 if self.band and artist == self.band else 0,   # artist = own band: own composition/arrangement
                     0 if kind in ("filler", "pause") else 1)).lastrowid
            song_id = songs[key]
            variants[key].append(title)

            comment = clean(get(row, "comment"))
            arr_id = self.con.execute(
                """INSERT INTO arrangement(song_id, stage_title, variant_label, duration_sec, solos_info,
                       stage_light, start_by, comment, is_acoustic_ok, audio_file_id, lyrics_file_id)
                   VALUES (?,?,?,?,?,?,?,?,?,?,?)""",
                (song_id, title, label, to_seconds(get(row, "duration")),
                 clean(get(row, "solos")), clean(get(row, "light")), clean(get(row, "start")), comment,
                 1 if comment and "akustik" in str(comment).lower() else 0,
                 self.media("audio", clean(get(row, "mp3"))),
                 self.media("lyrics", clean(get(row, "lyrics"))))).lastrowid

            for prio in (1, 2):
                self.import_cast(arr_id, prio, row, get, title)

            for i, person_name in readiness_cols:
                raw = clean(row[i] if i < len(row) else None)
                if raw is None:
                    continue
                state = READINESS.get(raw)
                note = None
                if state is None:
                    state, note = ("partial", raw) if str(raw).startswith("Ja") else ("no", raw)
                    self.report["Special values of substitutes"].append(f"{title} / {person_name}: {raw}")
                if kind in ("filler", "pause"):
                    continue  # fillers are "Ja" for everyone, no information
                self.con.execute("INSERT INTO arrangement_readiness VALUES (?,?,?,?)",
                                 (arr_id, self.person(person_name, 0), state, note))

        for key, titles in variants.items():
            if len(titles) > 1:
                self.report["Works with several versions (please check)"].append(
                    f"{key[0]} – {key[1]}: {', '.join(titles)}")
        return len(songs), sum(len(v) for v in variants.values())

    def import_cast(self, arr_id, prio, row, get, title):
        singer = clean(get(row, f"singer{prio}"))
        if prio == 2 and singer is None:
            return  # no 2nd singer
        raw = get(row, f"singer{prio}")
        raw = raw.strip() if isinstance(raw, str) else raw
        mode = SPECIAL_SINGERS.get(raw if raw is not None else "-", "persons")
        if prio == 2 and mode == "none":
            return
        cast_id = self.con.execute(
            """INSERT INTO arrangement_cast(arrangement_id, priority, singer_mode, pitch_shift,
                   guitar_tuning, song_key, bass_tuning, start_note) VALUES (?,?,?,?,?,?,?,?)""",
            (arr_id, prio, mode, clean(get(row, f"pitch{prio}")), clean(get(row, f"git{prio}")),
             clean(get(row, f"key{prio}")), clean(get(row, f"bass{prio}")),
             clean(get(row, f"note{prio}")))).lastrowid
        if mode == "persons":
            for pos, name in enumerate(str(singer).split("&"), start=1):
                name = name.strip()
                if name not in self.persons:
                    self.report["Singers only found in songs (added)"].append(f"{name} ({title})")
                self.con.execute("INSERT INTO arrangement_cast_singer VALUES (?,?,?)",
                                 (cast_id, self.person(name, 1), pos))

    # ---------- media files ----------
    def media(self, kind: str, legacy_ref) -> int | None:
        """Creates one placeholder (status 'missing') per file name, see link_media.py."""
        if legacy_ref is None:
            return None
        legacy_ref = str(legacy_ref)
        row = self.con.execute("SELECT id FROM media_file WHERE kind=? AND legacy_ref=?",
                               (kind, legacy_ref)).fetchone()
        if row:
            return row[0]
        return self.con.execute("INSERT INTO media_file(kind, legacy_ref) VALUES (?, ?)",
                                (kind, legacy_ref)).lastrowid

    # ---------- transitions ----------
    def import_transitions(self):
        if "Übergänge" not in self.wb.sheetnames:
            return 0
        n = 0
        for row in list(self.wb["Übergänge"].iter_rows(values_only=True))[1:]:
            a, b = (clean(row[0]), clean(row[1])) if len(row) > 1 else (None, None)
            if not (a and b):
                continue
            ids = [self.con.execute("SELECT id FROM arrangement WHERE stage_title=?", (t,)).fetchone()
                   for t in (a, b)]
            if None in ids:
                self.report["Transitions with an unknown title"].append(f"{a} -> {b}")
                continue
            self.con.execute("INSERT OR IGNORE INTO transition VALUES (?,?,NULL)", (ids[0][0], ids[1][0]))
            n += 1
        return n

    def source_version(self):
        if "Version" in self.wb.sheetnames:
            v = self.wb["Version"]["A1"].value
            return v.date().isoformat() if isinstance(v, dt.datetime) else str(v)
        return None


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--xlsx", required=True, type=Path)
    ap.add_argument("--db", required=True, type=Path)
    ap.add_argument("--band", help="name of your own band: songs by this artist count as own compositions")
    ap.add_argument("--schema", type=Path, default=Path(__file__).with_name("schema.sql"))
    ap.add_argument("--replace", action="store_true", help="overwrite an existing database file")
    args = ap.parse_args()

    if args.db.exists():
        if not args.replace:
            sys.exit(f"{args.db} already exists. Use --replace to overwrite it.")
        args.db.unlink()

    wb = openpyxl.load_workbook(args.xlsx, data_only=True, read_only=False)
    con = sqlite3.connect(args.db)
    con.execute("PRAGMA foreign_keys = ON")
    con.executescript(args.schema.read_text(encoding="utf-8"))

    imp = Importer(wb, con, args.band)
    with con:
        imp.import_persons()
        n_songs, n_arr = imp.import_songbase()
        n_trans = imp.import_transitions()
        n_audio, n_lyr = (con.execute("SELECT count(*) FROM media_file WHERE kind=?", (k,)).fetchone()[0]
                          for k in ("audio", "lyrics"))
        summary = (f"{n_songs} works, {n_arr} versions, {len(imp.persons)} people, "
                   f"{n_trans} transitions, {n_audio} MP3 and {n_lyr} lyrics placeholders")
        con.execute("INSERT INTO import_run(source, source_version, summary) VALUES (?,?,?)",
                    (args.xlsx.name, imp.source_version(), summary))
    con.close()

    print(f"Import finished: {summary}  ->  {args.db}")
    for section, lines in imp.report.items():
        print(f"\n## {section} ({len(lines)})")
        for line in lines:
            print(f"  - {line}")


if __name__ == "__main__":
    main()
