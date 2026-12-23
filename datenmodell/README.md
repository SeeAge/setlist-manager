# Data model (SQLite)

Data model of the web app. The import scripts take over a repertoire (“Songbase”) that was maintained in a Google Sheet with German column names.

## Files

| File | Purpose |
| --- | --- |
| `schema.sql` | SQLite schema |
| `demo.sql` | sample repertoire for `go run . -demo` |
| `import_songbase.py` | one-time import of the Songbase from the Excel export of the Google Sheet |
| `link_media.py` | links MP3s and lyrics files from the Nextcloud folder (nothing is copied) |

## Core ideas

- **Work** (`song`): artist + title, genre, BPM, year. Basis for the list of works for GEMA, the German performing rights society.
- **Version** (`arrangement`): exactly one row of the Songbase, e.g. "Angels (L)". This is what is planned in setlists.
- **Singer variant** (`arrangement_cast`): 1st singer / 2nd singer with priority and their own pitch, tuning and key.
  The order of the singers counts: voice 1 = white, voice 2/backing = cyan in the lyrics.
- **Gig, setlist, sections, entries**: the singers are chosen by attendance unless fixed.
- **Media** (`media_file`): MP3s stay in the Nextcloud, the database only stores the path.
- **Lyrics** (`lyrics`): formatted text, edited in the app; `.docx` is only a source for the import.
- **Change log** in `change_log`. Users and rights apply to all bands and are in a database of their own (`internal/accounts`).

## Import

Needs Python 3.10+ and `openpyxl` (`mutagen` optional for the length of MP3s).

```bash
# 1. Songbase in Google Sheets: File > Download > Microsoft Excel (.xlsx)
python3 import_songbase.py --xlsx "Songbase.xlsx" --db setlist.sqlite --replace

# 2. Link MP3s and lyrics (Nextcloud folder available locally, e.g. mounted on the NAS)
python3 link_media.py --db setlist.sqlite --source "/path/to/Nextcloud/MP3s" --kind audio
python3 link_media.py --db setlist.sqlite --source "/path/to/Lyrics" --kind lyrics
```

Both scripts print a report to check (works with several versions, duplicates left out
such as "Hallelujah 2", files not found).
