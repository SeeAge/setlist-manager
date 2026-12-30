-- =====================================================================
-- Setlist-Manager data model
-- Database: SQLite 3.35+ (set PRAGMA foreign_keys = ON when connecting)
-- "Sheet" in the comments = column of the Google Sheet the data was imported from.
-- =====================================================================
PRAGMA foreign_keys = ON;

-- ---------------------------------------------------------------------
-- People: band members and substitutes
-- ---------------------------------------------------------------------
CREATE TABLE person (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL UNIQUE,        -- displayed name ("Nora", "Hans-Peter")
    full_name       TEXT,
    is_member       INTEGER NOT NULL DEFAULT 1,     -- 1 = member of the band, 0 = substitute
    is_active       INTEGER NOT NULL DEFAULT 1,
    notes           TEXT,
    color           TEXT,                           -- #rrggbb: lyrics in people mode, singer color in setlists (NULL = none)
    print_color     TEXT,                           -- #rrggbb: singer color on white paper (print versions; NULL = same as color)
    email           TEXT                            -- for invitations to gigs in the Google calendar
);

-- Roles/instruments of a person (several possible)
-- A member of the band with roles but none for vocals only plays: part of the line-up of a gig, but no choice as a singer.
-- "Solo: Tim (L)" stays free text.
CREATE TABLE person_role (
    person_id       INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    role            TEXT    NOT NULL CHECK (role IN
                    ('vocal_m','vocal_f','guitar','bass','keys','drums','other')),
    PRIMARY KEY (person_id, role)
);

-- ---------------------------------------------------------------------
-- Work (song) = what is reported to GEMA; lyrics and MP3 belong here
-- Several rows of the Songbase ("Angels", "Angels (L)", "Angels (Akustik)") = 1 work
-- ---------------------------------------------------------------------
CREATE TABLE song (
    id              INTEGER PRIMARY KEY,
    kind            TEXT    NOT NULL DEFAULT 'song'
                    CHECK (kind IN ('song','medley','filler','pause')),  -- titles with "!" = filler/pause
    artist          TEXT,                           -- Sheet: Interpret (artist)
    title           TEXT    NOT NULL,               -- basic title without the suffix of the variant
    year            INTEGER,
    genre           TEXT,                           -- Pop, Rock, Party, Ballade, X-Mas ...
    bpm             REAL,
    -- GEMA: artist + title are enough. A different original title is optional.
    original_title  TEXT,                           -- if the title used on stage differs from the original title
    is_own_work     INTEGER NOT NULL DEFAULT 0,     -- own composition
    gema_relevant   INTEGER NOT NULL DEFAULT 1,     -- 0 for breaks/fillers/works in the public domain
    notes           TEXT,
    created_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    UNIQUE (artist, title)
);

-- ---------------------------------------------------------------------
-- Media files (MP3s, lyrics). MP3s stay in the Nextcloud,
-- the app only links them and plays them directly (no copying or syncing by hand).
-- storage = 'nextcloud': the file is in the Nextcloud, source_path is relative to the configured
--   base folder, which is mounted read-only.
-- storage = 'local': file in the data volume of the app, uploaded or taken over from the MP3 folder.
-- Offline (stage/phone): the browser caches the file; etag/sha256 show whether it has changed.
-- ---------------------------------------------------------------------
CREATE TABLE media_file (
    id              INTEGER PRIMARY KEY,
    kind            TEXT    NOT NULL CHECK (kind IN ('audio','lyrics','other')),
    status          TEXT    NOT NULL DEFAULT 'missing'
                    CHECK (status IN ('missing','linked')),  -- 'missing' = only a name from the import, not found yet
    storage         TEXT    NOT NULL DEFAULT 'nextcloud' CHECK (storage IN ('nextcloud','local')),  -- MP3 folder of the band / uploaded in the app
    source_path     TEXT,                           -- e.g. "Repertoire/Angels - Robbie Williams -1HT.mp3", uploaded files "app:/Angels.mp3"
    legacy_ref      TEXT,                           -- old name from the Songbase ("Mp3 Link" / "Lyrics File")
    mime_type       TEXT,
    size_bytes      INTEGER,
    etag            TEXT,                           -- WebDAV ETag or modification time, to detect changes
    sha256          TEXT,                           -- optional, cache key for offline copies
    duration_sec    INTEGER,
    linked_at       TEXT,
    UNIQUE (storage, source_path)
);
CREATE INDEX ix_media_legacy ON media_file(kind, legacy_ref);

-- ---------------------------------------------------------------------
-- Lyrics as formatted text in the app.
-- Edited in the app (also on a tablet), imported once from the .docx files.
-- Colors are stored by meaning: <span data-voice="..."> instead of fixed values (internal/richtext).
-- Two ways of working, color_mode per text:
--   voices:  1 lead voice (white), 2/bg second voice (blue), duet (green), all (pink),
--            audience (orange), cue = instructions (yellow)
--   persons: multi = several voices (white), p<person.id> = color of the person (person.color)
-- The colors of the voices are in app_setting 'lyrics.voices', to be changed under #/lyrics/colors.
-- ---------------------------------------------------------------------
CREATE TABLE lyrics (
    id              INTEGER PRIMARY KEY,
    title           TEXT    NOT NULL,               -- like the former file name ("Angels, Robbie Williams")
    content_html    TEXT    NOT NULL,               -- sanitized HTML from the editor
    color_mode      TEXT    NOT NULL DEFAULT 'voices' CHECK (color_mode IN ('voices','persons')),
    revision        INTEGER NOT NULL DEFAULT 1,     -- counts up with every change (offline copies, conflicts)
    source_media_id INTEGER REFERENCES media_file(id) ON DELETE SET NULL,  -- origin of the import (.docx)
    updated_by      INTEGER,                        -- app_user.id
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- ---------------------------------------------------------------------
-- Sheet music and notes for the keyboard player: formatted text like the lyrics,
-- with DOCX import, but without voice colors and with images (scanned sheet music).
-- The HTML only contains the hash of the image: <img data-img="sha256" data-w="width in pt">.
-- page: page format; the display is scaled to its width (tablet in landscape format).
-- ---------------------------------------------------------------------
CREATE TABLE sheet (
    id              INTEGER PRIMARY KEY,
    title           TEXT    NOT NULL,
    content_html    TEXT    NOT NULL,
    page            TEXT    NOT NULL DEFAULT 'landscape' CHECK (page IN ('landscape','portrait')),
    song_key        TEXT,                           -- key the sheet is written in; NULL = not set
    is_white        INTEGER NOT NULL DEFAULT 0 CHECK (is_white IN (0,1)),   -- 1 = shown on a white background, white text in black
    revision        INTEGER NOT NULL DEFAULT 1,
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE sheet_image (
    hash            TEXT    PRIMARY KEY,            -- SHA-256 (hex) of the file
    mime_type       TEXT    NOT NULL,
    data            BLOB    NOT NULL
);

-- ---------------------------------------------------------------------
-- Version (arrangement) = exactly one row of the Songbase
-- This is what is planned in a setlist.
-- ---------------------------------------------------------------------
CREATE TABLE arrangement (
    id              INTEGER PRIMARY KEY,
    song_id         INTEGER NOT NULL REFERENCES song(id) ON DELETE CASCADE,
    stage_title     TEXT    NOT NULL UNIQUE,        -- Sheet: Titel, exact ("Angels (L)") = key of the import
    variant_label   TEXT,                           -- suffix ("L", "Akustik", "Duett"), NULL = standard
    duration_sec    INTEGER,                        -- Sheet: Länge (length)
    solos_info      TEXT,                           -- Sheet: Solos / Weitere Infos (free text for the FOH mixer)
    stage_light     TEXT,                           -- Sheet: Bühnenlicht (stage lights)
    start_by        TEXT,                           -- Sheet: Start (who counts in / begins)
    comment         TEXT,                           -- Sheet: Kommentar (comment)
    is_acoustic_ok  INTEGER NOT NULL DEFAULT 0,     -- derived from the comment "Akustikgeeignet" (suitable for acoustic)
    audio_file_id   INTEGER REFERENCES media_file(id) ON DELETE SET NULL,   -- Sheet: Mp3 Link
    lyrics_file_id  INTEGER REFERENCES media_file(id) ON DELETE SET NULL,   -- Sheet: Lyrics File (.docx)
    -- Several versions may use the same file (e.g. "Angels" and "Angels (L)")
    is_active       INTEGER NOT NULL DEFAULT 1,     -- 0 = no longer in the repertoire
    sort_key        TEXT,
    created_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX ix_arrangement_song ON arrangement(song_id);

-- Lyrics of a version. A single text applies to all its singer variants. Several if, for example, a duet needs another
-- text than one singer alone: then arrangement_cast.lyrics_id says which one applies, and until that is chosen the
-- first one (lowest position) does.
CREATE TABLE arrangement_lyrics (
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    lyrics_id       INTEGER NOT NULL REFERENCES lyrics(id) ON DELETE CASCADE,
    position        INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (arrangement_id, lyrics_id)
);
CREATE INDEX ix_arrangement_lyrics ON arrangement_lyrics(lyrics_id);

-- Sheets of a version. Several if there is sheet music in different keys: which one applies and by how many
-- semitones to transpose follows from arrangement_cast.song_key of the singers.
CREATE TABLE arrangement_sheet (
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    sheet_id        INTEGER NOT NULL REFERENCES sheet(id) ON DELETE CASCADE,
    PRIMARY KEY (arrangement_id, sheet_id)
);
CREATE INDEX ix_arrangement_sheet ON arrangement_sheet(sheet_id);

-- ---------------------------------------------------------------------
-- Recordings of a version: the original, the original in the key of the band, a rehearsal or gig,
-- karaoke, a second voice. arrangement.audio_file_id is the default one and always among them.
-- ---------------------------------------------------------------------
CREATE TABLE recording (
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    media_file_id   INTEGER NOT NULL REFERENCES media_file(id) ON DELETE CASCADE,
    kind            TEXT    NOT NULL CHECK (kind IN ('original','transposed','live','karaoke','voice')),
    label           TEXT,                           -- tells several of a kind apart ("-1HT", "Rehearsal in May")
    PRIMARY KEY (arrangement_id, media_file_id)
);
CREATE INDEX ix_recording_media ON recording(media_file_id);

-- Passages of a version that a user practices in a loop, valid for all its recordings.
CREATE TABLE practice_mark (
    id              INTEGER PRIMARY KEY,
    user_id         INTEGER NOT NULL,               -- user.id in users.sqlite, 0 = without login
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    name            TEXT    NOT NULL,
    start_ms        INTEGER NOT NULL,
    end_ms          INTEGER NOT NULL
);
CREATE INDEX ix_practice_mark ON practice_mark(arrangement_id);

-- ---------------------------------------------------------------------
-- Singer variant of a version: 1st singer (priority 1), 2nd singer (priority 2) ...
-- Each variant has its own pitch/tuning/key (Sheet: "1. TonL" / "2. TonL" etc.)
-- The setlist takes the variant with the lowest priority whose singers are all present.
-- ---------------------------------------------------------------------
CREATE TABLE arrangement_cast (
    id              INTEGER PRIMARY KEY,
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    priority        INTEGER NOT NULL,               -- 1 = preferred
    singer_mode     TEXT    NOT NULL DEFAULT 'persons'
                    CHECK (singer_mode IN ('persons','all','unknown','none')),
                    -- 'all' = "Alle", 'unknown' = "?", 'none' = no vocals (instrumental/filler)
    pitch_shift     TEXT,                           -- Sheet: TonL, pitch ("-1HT", "Capo 1", "-1HT Capo 1")
    guitar_tuning   TEXT,                           -- Sheet: Git, guitar tuning ("E", "Es", "DDs")
    song_key        TEXT,                           -- Sheet: Tonart, key ("Gm", "Am, Eb, G")
    bass_tuning     TEXT,                           -- Sheet: Bass
    start_note      TEXT,                           -- Sheet: Tonvorgabe (starting note)
    is_duet         INTEGER NOT NULL DEFAULT 0 CHECK (is_duet IN (0,1)),
                    -- Duet: counts proportionally per singer (2 singers = 0.5 each). Otherwise only the first voice counts,
                    -- the others sing backing vocals. Formerly "Duett" in the title.
    lyrics_id       INTEGER REFERENCES lyrics(id) ON DELETE SET NULL,
                    -- which of the lyrics of the version these singers use; only matters if there are several
    UNIQUE (arrangement_id, priority)
);

-- Singers of a singer variant. "Ben&Nora" -> 2 rows, the order matters:
-- position 1 = first voice (lyrics white), position 2 = second voice/backing (lyrics cyan).
CREATE TABLE arrangement_cast_singer (
    cast_id         INTEGER NOT NULL REFERENCES arrangement_cast(id) ON DELETE CASCADE,
    person_id       INTEGER NOT NULL REFERENCES person(id),
    position        INTEGER NOT NULL,
    PRIMARY KEY (cast_id, person_id)
);

-- Can substitute X play this version? (Sheet: one column per substitute)
CREATE TABLE arrangement_readiness (
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    person_id       INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    readiness       TEXT    NOT NULL CHECK (readiness IN ('yes','no','prep','partial')),
                    -- 'prep' = with preparation, 'partial' = e.g. "Ja, male part"
    note            TEXT,
    PRIMARY KEY (arrangement_id, person_id)
);

-- Parts of a medley (GEMA wants every work in it separately)
-- In the Sheet only noted as free text, to be added by hand.
CREATE TABLE medley_part (
    medley_song_id  INTEGER NOT NULL REFERENCES song(id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    part_song_id    INTEGER REFERENCES song(id),    -- if the work is also in the repertoire on its own
    artist          TEXT,
    title           TEXT,
    PRIMARY KEY (medley_song_id, position)
);

-- Fixed transitions: song A is always followed by song B (Sheet: Übergänge)
CREATE TABLE transition (
    from_arrangement_id INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    to_arrangement_id   INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
    note                TEXT,
    PRIMARY KEY (from_arrangement_id, to_arrangement_id)
);

-- ---------------------------------------------------------------------
-- Gig
-- ---------------------------------------------------------------------
CREATE TABLE gig (
    id              INTEGER PRIMARY KEY,
    date            TEXT    NOT NULL,               -- ISO "2026-12-31", '' = not fixed yet (only without a setlist)
    state           TEXT    NOT NULL DEFAULT 'confirmed'
                    CHECK (state IN ('application','inquiry','confirmed','cancelled','cancelled_band')),  -- cancelled = by the organizer
    arrive_time     TEXT,                           -- on site, "16:00"
    soundcheck_time TEXT,
    start_time      TEXT,                           -- "20:00"
    title           TEXT,                           -- e.g. "New Year's Eve party"
    venue_name      TEXT,                           -- venue
    venue_address   TEXT,                           -- for the list of works for GEMA
    organizer       TEXT,                           -- organizer (GEMA)
    target_duration_sec INTEGER,                    -- Sheet: Soll Dauer (target length), including breaks
    approx          TEXT,                           -- which times are approximate: 'arrive,soundcheck,start,duration'
    kind            TEXT,                           -- kind of event, free text
    audience        TEXT,                           -- 'public', 'private', NULL = open
    overnight       TEXT,                           -- 'yes', 'no', NULL = open
    pa              TEXT,                           -- technology, free text each
    equipment       TEXT,                           -- what the band brings along
    backline        TEXT,
    mixer           TEXT,
    fx              TEXT,
    fee             TEXT,                           -- fee and admission: only administrators get to see them
    admission       TEXT,
    version         INTEGER NOT NULL DEFAULT 1,     -- counts up with every change, also from the setlist
    gema_reported_at TEXT,                          -- when the list of works was reported
    notes           TEXT,
    created_at      TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- Who is there (Sheet: Anwesend? + substitutes per instrument). A member of the band without a row: not known yet.
CREATE TABLE gig_participant (
    gig_id          INTEGER NOT NULL REFERENCES gig(id) ON DELETE CASCADE,
    person_id       INTEGER NOT NULL REFERENCES person(id),
    role            TEXT,                           -- for substitutes: the instrument they stand in for
    is_substitute   INTEGER NOT NULL DEFAULT 0,
    -- Substitute singers: whom the substitute replaces.
    -- Whether they can sing it is only checked for songs the replaced person sings, or "Alle" (all).
    replaces_person_id INTEGER REFERENCES person(id),
    -- Members: NULL = present, 'open' = not known yet, 'sought' = absent and a substitute is being looked for.
    attendance      TEXT    CHECK (attendance IN ('open','absent','sought')),
    PRIMARY KEY (gig_id, person_id)
);

-- What the band was paid for a gig and how it was split, in cents. A gig without a row: not entered yet.
CREATE TABLE gig_fee (
    gig_id          INTEGER PRIMARY KEY REFERENCES gig(id),  -- no cascade: the split is kept for the tax return
    amount          INTEGER NOT NULL,
    band_amount     INTEGER NOT NULL DEFAULT 0,     -- stays with the band (partnership)
    paid_on         TEXT    NOT NULL DEFAULT '',    -- day of the payment, '' = the day of the gig counts
    note            TEXT    NOT NULL DEFAULT '',
    lineup          TEXT    NOT NULL DEFAULT '',    -- who was there when it was split, "1,2,-7" (- = substitute)
    version         INTEGER NOT NULL DEFAULT 1
);

-- Who gets how much. The amounts and names are kept as they were, even if the line-up changes or a person is deleted.
CREATE TABLE gig_fee_share (
    id              INTEGER PRIMARY KEY,
    gig_id          INTEGER NOT NULL REFERENCES gig_fee(gig_id) ON DELETE CASCADE,
    person_id       INTEGER REFERENCES person(id) ON DELETE SET NULL,
    name            TEXT    NOT NULL,
    is_substitute   INTEGER NOT NULL DEFAULT 0,
    is_fixed        INTEGER NOT NULL DEFAULT 0,     -- entered by hand; 0 = equal share of the rest
    amount          INTEGER                         -- NULL = substitute whose pay is not entered yet
);
CREATE INDEX ix_gig_fee_share ON gig_fee_share(gig_id);

-- Entries the app has written into the Google calendar (internal/gcal). Not deleted with the gig, so that the sync finds what to remove.
CREATE TABLE gcal_event (
    event_id        TEXT    PRIMARY KEY,            -- at Google
    gig_id          INTEGER NOT NULL,
    gig_created     TEXT    NOT NULL,               -- gig.created_at, because the id of a deleted gig may be used again
    part            TEXT    NOT NULL,               -- 'arrive', 'soundcheck', 'gig'
    calendar_id     TEXT    NOT NULL,
    hash            TEXT    NOT NULL,               -- of what was written last, '' = not through yet
    notice          TEXT    NOT NULL,               -- hash of what guests get a mail about
    invited         TEXT    NOT NULL,               -- mail addresses the app has entered as guests, with spaces between
    gig_date        TEXT    NOT NULL
);

-- ---------------------------------------------------------------------
-- Mileage log of the users (internal/editor/logbook.go). user_id = user.id in users.sqlite.
-- ---------------------------------------------------------------------
-- What a user has changed about a trip; without a row it follows from the gig or the calendar.
CREATE TABLE trip (
    id              INTEGER PRIMARY KEY,
    user_id         INTEGER NOT NULL,
    gig_id          INTEGER REFERENCES gig(id) ON DELETE CASCADE,   -- NULL = to the rehearsal or meeting on that date
    date            TEXT    NOT NULL DEFAULT '',    -- of the rehearsal or meeting, '' for a gig
    meeting         TEXT    NOT NULL DEFAULT '',    -- start of the meeting ("19:00", "all-day"), '' = no meeting
    counts          INTEGER,                        -- 1 = driven, 0 = not, NULL = as the gig says
    via             TEXT    NOT NULL DEFAULT '' CHECK (via IN ('','there','both')),  -- by way of the rehearsal room: on the way there, or both ways
    km              REAL                            -- entered by hand, there and back; NULL = calculated
);
CREATE INDEX ix_trip ON trip(user_id);

-- Which person of the band a user is. Without a row it is guessed from the name.
CREATE TABLE user_person (
    user_id         INTEGER PRIMARY KEY,
    person_id       INTEGER REFERENCES person(id) ON DELETE CASCADE  -- NULL = not in this band
);

-- ---------------------------------------------------------------------
-- Setlist. A gig usually has one setlist; gig_id NULL = template.
-- Gig and setlist share date, times, venue and people: they are only stored in gig and gig_participant.
-- ---------------------------------------------------------------------
CREATE TABLE setlist (
    id              INTEGER PRIMARY KEY,
    gig_id          INTEGER REFERENCES gig(id) ON DELETE CASCADE,
    name            TEXT    NOT NULL,               -- as created; the app shows band, date, occasion and venue instead
    is_template     INTEGER NOT NULL DEFAULT 0,
    genre_filter    TEXT,                           -- Sheet: Genre Filter
    duration_padding_pct REAL NOT NULL DEFAULT 0,   -- padding on song length in %
    version         INTEGER NOT NULL DEFAULT 1,     -- counts up with every change
    created_by      INTEGER,                        -- app_user.id (foreign key not enforced, the table comes further down)
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- Sections: Set 1..5, encore, reserve, "not today". Default names are stored in German.
CREATE TABLE setlist_section (
    id              INTEGER PRIMARY KEY,
    setlist_id      INTEGER NOT NULL REFERENCES setlist(id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    kind            TEXT    NOT NULL CHECK (kind IN ('set','encore','reserve','excluded')),
    name            TEXT    NOT NULL,               -- "Set 1", "Zugabe"
    -- Break after this section (instead of a "!Pause" comment at the end of the set).
    -- Counts for the start/end times of the sets and the ETA on stage.
    break_after_sec INTEGER NOT NULL DEFAULT 0,
    UNIQUE (setlist_id, position)
);

CREATE TABLE setlist_entry (
    id              INTEGER PRIMARY KEY,
    section_id      INTEGER NOT NULL REFERENCES setlist_section(id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    arrangement_id  INTEGER NOT NULL REFERENCES arrangement(id),
    cast_id         INTEGER REFERENCES arrangement_cast(id),  -- NULL = automatic by attendance
    is_reserve      INTEGER NOT NULL DEFAULT 0,     -- Sheet: reserve mark "x" within a set
    note            TEXT,                           -- difference for this gig only
    skip_change     INTEGER NOT NULL DEFAULT 0,     -- skip the automatic guitar change before this song
    UNIQUE (section_id, position)
);
CREATE INDEX ix_entry_arrangement ON setlist_entry(arrangement_id);

-- ---------------------------------------------------------------------
-- Users and rights.
-- ---------------------------------------------------------------------
-- Not used: users, rights and logins apply to all bands and are therefore stored centrally in
-- users.sqlite (internal/accounts). change_log names the user in diff_json.
CREATE TABLE app_user (
    id              INTEGER PRIMARY KEY,
    person_id       INTEGER UNIQUE REFERENCES person(id) ON DELETE SET NULL,  -- link to the band member
    login           TEXT    NOT NULL UNIQUE COLLATE NOCASE,                   -- e-mail address or username
    display_name    TEXT    NOT NULL,
    password_hash   TEXT,                           -- NULL = invitation still open
    is_active       INTEGER NOT NULL DEFAULT 1,
    created_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    last_login_at   TEXT
);

-- admin       = manage users, everything
-- repertoire  = maintain songs, versions, singers, media
-- setlist     = create/edit gigs and setlists
-- viewer      = read only, stage view, listen to MP3s
CREATE TABLE app_user_role (
    user_id         INTEGER NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    role            TEXT    NOT NULL CHECK (role IN ('admin','repertoire','setlist','viewer')),
    PRIMARY KEY (user_id, role)
);

-- Change log: who changed what and when
CREATE TABLE change_log (
    id              INTEGER PRIMARY KEY,
    user_id         INTEGER REFERENCES app_user(id) ON DELETE SET NULL,
    changed_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    entity          TEXT    NOT NULL,               -- table name, e.g. 'arrangement'
    entity_id       INTEGER NOT NULL,
    action          TEXT    NOT NULL CHECK (action IN ('create','update','delete')),
    diff_json       TEXT                            -- changed fields old/new
);
CREATE INDEX ix_change_log_entity ON change_log(entity, entity_id);

-- Settings of the app as JSON per key (e.g. 'lyrics.voices'); 'band.name' = displayed name of the band as plain text
CREATE TABLE app_setting (
    key             TEXT    PRIMARY KEY,
    value           TEXT    NOT NULL,
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- ---------------------------------------------------------------------
-- Import log (which version of the Sheet was imported when)
-- ---------------------------------------------------------------------
CREATE TABLE import_run (
    id              INTEGER PRIMARY KEY,
    source          TEXT    NOT NULL,
    source_version  TEXT,
    imported_at     TEXT    NOT NULL DEFAULT (datetime('now')),
    summary         TEXT
);

-- ---------------------------------------------------------------------
-- Views
-- ---------------------------------------------------------------------
-- GEMA list of works of a gig: every work played once, without fillers/breaks/reserve
CREATE VIEW v_gema_musikfolge AS
SELECT g.id AS gig_id, g.date, g.venue_name, g.organizer,
       s.artist, COALESCE(s.original_title, s.title) AS title,
       MIN(sec.position * 1000 + e.position) AS first_played
FROM gig g
JOIN setlist sl          ON sl.gig_id = g.id
JOIN setlist_section sec ON sec.setlist_id = sl.id AND sec.kind IN ('set','encore')
JOIN setlist_entry e     ON e.section_id = sec.id AND e.is_reserve = 0
JOIN arrangement a       ON a.id = e.arrangement_id
JOIN song s              ON s.id = a.song_id
WHERE s.kind IN ('song','medley') AND s.gema_relevant = 1
GROUP BY g.id, s.id;

-- Singers of a singer variant as text ("Ben&Nora"), as in the Sheet
CREATE VIEW v_cast_label AS
SELECT c.id AS cast_id, c.arrangement_id, c.priority,
       CASE c.singer_mode
         WHEN 'all' THEN 'Alle' WHEN 'unknown' THEN '?' WHEN 'none' THEN '-'
         ELSE (SELECT group_concat(name, '&') FROM
                (SELECT p.name FROM arrangement_cast_singer cs JOIN person p ON p.id = cs.person_id
                 WHERE cs.cast_id = c.id ORDER BY cs.position))
       END AS singers
FROM arrangement_cast c;
