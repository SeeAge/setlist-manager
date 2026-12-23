#!/usr/bin/env python3
"""
Links MP3s and lyrics that stay in the Nextcloud with the placeholders from
import_songbase.py. Nothing is copied: only the path relative to the Nextcloud folder is stored.

Usage (Nextcloud folder available locally, e.g. mounted on the NAS or by desktop sync):
    python3 link_media.py --db setlist.sqlite --source "/path/to/MP3s" [--kind audio] [--hash]

Matching: legacy_ref of the placeholder ("Angels - Robbie Williams -1HT" or "XMAS Songs/Hallelujah - ...")
+ ".mp3" or ".docx", first as a relative path, otherwise just the file name anywhere below --source
(upper/lower case does not matter). --hash also computes SHA-256 (slower).
At the end: list of the placeholders without a matching file.
"""
from __future__ import annotations

import argparse
import hashlib
import sqlite3
from pathlib import Path

EXT = {"audio": (".mp3",), "lyrics": (".docx",)}
MIME = {".mp3": "audio/mpeg",
        ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def mp3_duration(path: Path) -> int | None:
    try:
        from mutagen.mp3 import MP3  # optional
        return round(MP3(path).info.length)
    except Exception:
        return None


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--db", required=True, type=Path)
    ap.add_argument("--source", required=True, type=Path)
    ap.add_argument("--hash", action="store_true", help="compute SHA-256 of each file")
    ap.add_argument("--kind", choices=["audio", "lyrics"], default="audio")
    args = ap.parse_args()

    exts = EXT[args.kind]
    by_rel = {str(p.relative_to(args.source)).lower(): p for p in args.source.rglob("*")
              if p.is_file() and p.suffix.lower() in exts}
    by_name: dict[str, Path] = {}
    for rel, p in by_rel.items():
        by_name.setdefault(p.name.lower(), p)

    con = sqlite3.connect(args.db)
    con.execute("PRAGMA foreign_keys = ON")
    missing, stored = [], 0
    rows = con.execute("SELECT id, legacy_ref FROM media_file WHERE kind=? AND status='missing'",
                       (args.kind,)).fetchall()
    with con:
        for media_id, ref in rows:
            src = None
            for ext in exts:
                cand = f"{ref}{ext}".lower()
                src = by_rel.get(cand) or by_name.get(Path(cand).name)
                if src:
                    break
            if src is None:
                missing.append(ref)
                continue
            rel = str(src.relative_to(args.source))
            st = src.stat()
            con.execute(
                """UPDATE media_file SET status='linked', storage='nextcloud', source_path=?, mime_type=?,
                       size_bytes=?, etag=?, sha256=?, duration_sec=?, linked_at=datetime('now') WHERE id=?""",
                (rel, MIME.get(src.suffix.lower()), st.st_size, str(int(st.st_mtime)),
                 sha256(src) if args.hash else None,
                 mp3_duration(src) if args.kind == "audio" else None, media_id))
            stored += 1
    con.close()
    print(f"{stored} files linked, {len(missing)} without a matching file.")
    for ref in missing:
        print(f"  - {ref}")


if __name__ == "__main__":
    main()
