# Data model (SQLite)

Data model of the web app. It grew out of a repertoire (“Songbase”) that was maintained in a Google Sheet.

## Files

| File | Purpose |
| --- | --- |
| `schema.sql` | SQLite schema |
| `demo.sql` | sample repertoire for `go run . -demo` |

## Core ideas

- **Work** (`song`): artist + title, genre, BPM, year. Basis for the list of works for GEMA, the German performing rights society.
- **Version** (`arrangement`): exactly one row of the Songbase, e.g. "Angels (L)". This is what is planned in setlists.
- **Singer variant** (`arrangement_cast`): 1st singer / 2nd singer with priority and their own pitch, tuning and key.
  The order of the singers counts: voice 1 = white, voice 2/backing = cyan in the lyrics.
- **Gig, setlist, sections, entries**: the singers are chosen by attendance unless fixed.
- **Media** (`media_file`): MP3s stay in the Nextcloud, the database only stores the path.
- **Lyrics** (`lyrics`): formatted text, edited in the app; `.docx` is only a source for the import. A version can have
  several (`arrangement_lyrics`), then each singer variant chooses one (`arrangement_cast.lyrics_id`).
- **Change log** in `change_log`. Users and rights apply to all bands and are in a database of their own (`internal/accounts`).
