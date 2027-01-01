# Manual

All features of Setlist-Manager in detail. For an overview and a quick start see the [README](../README.md),
for the installation on a Synology NAS see [synology.md](synology.md).

This manual uses the names of the English user interface.

## Overview and names

The start page (`#/`) is called **Setlist-Manager** and leads to all tools. Every tool has the button
“⌂ Overview” at the top left, which leads back there. The names are defined in one place (`ui/js/nav.js`):

| Name | Address | Purpose |
|---|---|---|
| **Gigs** | `#/gigs` | the gigs of the year with times, venue, line-up, technology |
| **Calendar** | `#/calendar` | the Google calendar of the band with gigs and absences |
| **Fees** | `#/fees` | what the band was paid in a year and who got how much; only for administrators and users with the right to it |
| **Setlists** | `#/editor` | put songs together, print versions |
| **Vocals** | `#/vocals` | setlist and lyrics at the gig for the singers, offline, foot switch |
| **Metronome** | `#/metronome` | setlist with tempo and a metronome for each song for the drummer, offline |
| **Keyboard** | `#/keyboard` | setlist with sheet music for the keyboard player, offline |
| **Practice** | `#/practice` | listen to the MP3s of a setlist in order, also offline |
| **Mileage log** | `#/logbook` | your own trips to rehearsals and gigs, with kilometers and euros for the tax return |
| **Repertoire** | `#/songs` | songs, versions, singers, keys, files |
| **Audio** | `#/audio` | recordings of every song (original, transposed, rehearsal, karaoke, second voice) with a player |
| **Lyrics** | `#/lyrics` | edit lyrics |
| **Sheet music** | `#/sheets` | edit sheet music and notes, DOCX import |
| **People** | `#/people` | band and substitutes, colors of the singers |
| **Lyrics colors** | `#/lyrics/colors` | colors for voices |
| **Bands** | `#/bands` | create, rename and delete bands, administrators only |
| **Users** | `#/users` | users and rights, administrators only |
| **My account** | `#/account` | change your own password, your home address, your own exercises, access for a player app, sign out |

The former German addresses (`#/buehne`, `#/texte` …) lead to the current ones, so old bookmarks keep working (`ui/js/addresses.js`).

Under “Upcoming gigs” the overview shows the next three gigs that are not cancelled, with buttons for the gig and, if there is a setlist, for the editor, printing and the live views.

## Appearance (light, dark, stage) and language

- The **tools** (overview, setlists, repertoire, lyrics, people, lyrics colors) come in light and dark.
  The button at the top right switches: **System** (same as the device) → **Light** → **Dark**. The choice applies per device.
- **Language**: English (EN) or German (DE), chosen at the top of the overview. The choice applies per device; without a choice the
  language of the browser is used. Both work offline too. The data of the band (titles, keys, genres, names you typed)
  stays as entered; default names such as “Encore” are shown in the chosen language.
- **Full screen**: the button next to it hides the bars of the browser and the tablet; in the live views it is at the bottom.
  Full screen stays on when you switch between tools. After switching bands or reloading it comes back with the
  next tap. If the app is installed on the device and already runs in full screen, there is no button.
- **Vocals**, **Metronome** and **Keyboard** are always black at the gig, so that the screen gives off as little light as
  possible. Borders and labels are a dimmed gray; only the song titles in the colors of the singers and the lyrics stand out.
  The current song is marked with a white bar on the left, songs already played are dimmed.
- **Lyrics** are on black in the editor too, just as the singers see them on stage. The colors of voices and
  people stay the same.
- Colors and spacing are CSS variables at the top of `ui/css/app.css`; the blue accent color does not clash with
  any default singer color. On a light background, singer names have a colored dot instead of colored text.

## Architecture

- **Server (Go, standard library plus SQLite driver and HTML parser):** API, rights, data storage in SQLite,
  DOCX and CSV import, serving the MP3s.
- **Web app (HTML/CSS/JavaScript without a build step, PWA):** all tools and live views.
  A service worker keeps the app on the device; “Save offline” stores the setlist, all
  lyrics and the colors in the browser.
  After an update the app shows “A new version of Setlist-Manager is available.” with “Reload” at the bottom
  (not on stage, never automatically).
- **Version:** the bottom of the overview shows the version of the server: the release, or “Dev version” with the commit. Both link to GitHub.
  To see it in an image you build yourself: `docker build --build-arg COMMIT=$(git rev-parse HEAD) -t setlist-manager .`
  `go build` in a Git clone finds the commit itself, `go run` only with `-buildvcs=true`.
- **Docker image:** about 140 MB (Ubuntu with Rubber Band and LAME for transposing, plus the static Go binary of about 11 MB, SQLite without CGO), amd64 and arm64.
- **Texts:** the texts in the code are English, translations are in `ui/js/lang/`. `ui/js/i18n.js` describes how to add a language.

## Gigs (`#/gigs`)

The gigs of a year in a table, on the phone as a list. A click opens a gig next to it. Every band has its own gigs.
The table shows date, status, occasion, venue, on site, soundcheck, start, length with breaks, line-up and setlist.
Next to an open gig it leaves out on site, soundcheck, length with breaks and the columns you have added.

- **Columns:** “Columns” at the top opens the list of columns, see [Columns of the tables](#columns-of-the-tables). All other fields of a gig can be
  added there, such as address, organizer, technology or notes. Fee and admission only appear for those who may see them.
- **Edit in the table:** as in the repertoire, the cells become inputs: date, status, occasion, venue, times, length and line-up. Enter / Shift+Enter goes to
  the row below / above, Esc takes back the typing. Rows keep their place until “Done”. “›” opens the form with all fields. Not offered on the phone, a tap opens the form there.
- **Status:** application, inquiry, confirmed, cancelled (organizer), cancelled (band). Who cancelled is only for information, everything else is the same for both. A gig may have no date yet; it then appears at the end of the current and later years.
- **Times:** on site, soundcheck, start and the length with breaks. “approx.” marks what is not certain.
- **Line-up:** in a new gig the whole band is there. A click on a name changes between there, missing and not known yet. For somebody who
  is missing, choose the substitute who stands in, or “wanted” as long as nobody is found; the table then points it out. Only substitutes whose roles
  under “People” fit are offered. Further substitutes who replace nobody can be added.
  Somebody who sings and plays an instrument is replaced at the instrument only; the songs they sing are simply left out of the setlist.
- **Musicians who only play** are entered under “People” as “Band” with their instrument. They belong to the line-up but are no choice as a singer.
- **Technology, organizer, notes** and more are free text, with suggestions from earlier gigs. **Fee and admission** are visible to administrators and to users
  with the right “See the fees”; the server does not send them to anybody else.
- **Setlist:** “Create” leads to a new setlist for this gig, empty or from a template. Gig and setlist share date, start, venue, occasion, length and
  line-up: a change on one side is there on the other. For the setlist, “not known yet” counts as not present.
- **Calendar:** once a date is entered, the form lists what else is in the [Google calendar of the band](#google-calendar-of-the-band) on that day, such as absences.
- **Saving** happens at once after every change, with undo and redo for your own changes on this page.
- **Deleting:** deleting a setlist keeps its gig. A gig can only be deleted when it has no setlist and no fee entered under “Fees”.
- Everyone signed in may view the gigs, only the roles setlist and admin may edit. Substitutes see only their own gigs: times, venue, address and line-up.

## Fees (`#/fees`)

What the band was paid in a year and how it was split, as an overview for the tax return. The tile and the page are only there for administrators and users with the
right “See the fees” (see [Users and rights](#users-and-rights)); to change something, the right “Edit setlists” is needed as well. Amounts are in euros.

- **Which gigs:** all confirmed gigs with a date, cancelled ones only if a fee is agreed or entered. A click opens the split next to the table.
- **Splitting:** enter the fee, then what stays with the band (partnership) and what the substitutes get. The rest is shared equally by the members who were
  there according to the line-up of the gig, to the cent. Ticks add or leave out members. An amount typed in for somebody stays fixed (“by hand”) and the others share the rest; “↺” leads
  back to the equal share. The parts can never be more than the fee; if all are entered by hand and something is left, the table points it out.
- **Remove a fee:** empty the amount, or use “Remove fee …” at the bottom of the form. The gig then counts as missing its fee again; “Undo” brings the split back.
- **Agreed fee:** the free text “Fee” of the gig is shown and can be taken over if it is a plain amount. It is not changed from here.
- **Line-up changed later:** the split stays as it was and the table points it out. Choose “Split again with the new line-up” or “Keep the split”.
  The names and amounts are also kept when a substitute is deleted.
- **Year:** a fee counts for the year of “Paid on”, without a date for the year of the gig. That matters for a gig in December that is paid in January.
- **Totals:** only fees entered count; the page says how many are missing. The second table shows what everybody got. A click on a name, or the choice at the top, shows
  the gigs of one person with their share.
- **Print / CSV:** the table as shown, for the whole band or one person. The CSV opens in Excel and other spreadsheets.
  Gigs with a fee of 0 are left out of the print; if there are any, a tick at the top prints them as well. Gigs whose fee is still missing are printed, and the CSV has all fees entered.
- **Saving** happens at once after every change, with undo and redo for your own changes on this page.
- API: `GET /api/fees`, `PUT` and `DELETE /api/fees/<gig>`; amounts are in cents.

## Setlists (`#/editor`)

Repertoire, gigs and setlists are stored in SQLite
(one database per band, schema in `datamodel/schema.sql`).

- **Create a setlist** for a planned gig, or with date and venue for a new one, optionally with the songs of an earlier setlist as a template.
- **Name:** made from the band and the gig, “band - YY-MM-DD - occasion venue”, such as “First Band - 26-12-21 - Christmas market Springfield”, and
  follows every change. If the occasion already contains the venue, it is not repeated.
- **New setlist from an old one:** “Use as template” in the list or “New setlist from this” in the editor.
  Copies all sets with songs, order, reserve, fixed singers, target length and start time;
  attendance and substitutes are entered anew for the new gig, and the padding comes from the general setting.
- **General padding:** under “Settings” in the list of setlists (admin only), 7% by default. Applies to every
  new setlist, also from a template; existing ones keep their value, and it can still be changed per setlist.
- **Typing songs:** every section has an input field with autocompletion over title and artist,
  including parts of words (“vel ac” finds “Black Velvet (Acoustic)”). ↑/↓ choose, Enter inserts, the field stays active.
  Comments and fillers (titles starting with “!”) only appear if you search for them: “!” or a word from them.
- **Song list** on the right, shown and hidden with “Song list” in the header (the device remembers the choice; on narrow
  screens it opens on top and is closed at first): filter by genre, singer, “unplanned only”,
  “only with singers who are present”, what the substitutes can play and songs suitable for acoustic sets. “+” adds to the marked section.
- **Drag and drop** within and between sections and from the song list. With the mouse, drag any part of the row
  (title, background or handle ⠿). By touch, use the handle ⠿, or press and hold the row in the setlist and then drag;
  a simple swipe scrolls.
- **Select and deselect:** a click on the title or background does exactly what a click on the checkbox does: it adds the
  song to the selection, another click removes it. Shift+click adds a range.
- **Moving several songs together:** if you drag a selected song, the whole block moves along, also into
  another section; a song that is not selected moves alone. As soon as something is selected, a bar appears at the bottom with
  “Up”, “Down”, “Move to …” (to the end of a section), “Reserve” and “Remove” for the whole selection. Songs that are not adjacent become one
  block in setlist order. The selection remains after moving; Esc clears it.
- **Inserting between two songs:** point between two rows with the mouse and click “+” (touch: tap the pale “+”
  at the left of the dividing line). An input field opens at this position; Enter inserts and the field
  moves along, so you can insert several songs or “!” comments one after the other. Esc closes it. While it is open,
  “+” in the song list inserts there too.
- **Keyboard in the list:** ↑/↓ move, Enter or Ins = insert below (Shift+Enter above), Alt+↑/↓ move the song,
  Shift+↑/↓ = select a range, space = select/deselect the song, R = reserve, Del = remove.
  On a selected song, Alt+↑/↓, R and Del apply to the whole selection, also after a click into the bar at the bottom.
  Ctrl+A selects all songs of the setlist.
- **Undo and redo:** buttons at the top or Ctrl+Z and Ctrl+Y (also Ctrl+Shift+Z), up to 100 steps. After a
  new change there is nothing left to redo.
- **Sections:** set, encore, reserve, “Not today” (a parking area that counts nowhere); as many as you like.
  “+ Set” at the end of a section inserts a set right after it, “+ Set before” at the top inserts one before the first.
  The default names (“Set 1”, “Set 2” …) are renumbered, names you typed stay.
- **Breaks:** every set and every encore has “Break afterwards … min”. From start time, song lengths, padding and breaks
  the editor shows the start and end of every set, the end of the gig, the sum of the breaks and the total length with breaks. The lists of setlists
  (overview and “Setlists”) show songs, length, number of breaks and total length. A break after the
  last set does not count. On stage the break becomes a row of its own that counts towards the remaining time and the ETA; it
  shows a break card with “back at …” (from the moment the card is opened) and a countdown. The printout shows breaks and
  clock times.
- **Duet:** songs whose singers are marked as a duet in the repertoire show “Duet” next to the title, in the setlist and in the song list.
  It follows the singers chosen for the setlist: if one is absent and somebody sings alone, the mark is gone.
  “(Duet)” or “(Duett)” in the title is left out next to the mark; the title in the repertoire stays as it is.
- **Rules, checked live:** singers by attendance (1st singer, otherwise 2nd singer, otherwise “no singer”;
  can also be fixed per song), songs per singer without reserve (solo 1, duet 0.5 each, “All” 1 for everyone),
  length per section and in total with padding in % and the deviation from the target length (always including breaks;
  under 3 minutes green, up to 10 minutes yellow, above that red), reserve counted separately, duplicates (also across
  different versions of a work), fixed transitions (broken/missing, with “insert”), substitutes who cannot play a song
  or only with preparation, “RAUS” (German for “out”) in Solos / info.
- **After a gig with a substitute:** “Can play the songs …” next to the substitute lists the songs of the setlist that are not
  set to “Yes” for this person yet. One click sets them to “Yes” in the repertoire. Songs in reserve are listed but not ticked, “Not today” is left
  out. Needs the right to edit the repertoire, and can be taken back there with “Undo”.
- **Saving** happens automatically after every change. If somebody else has saved the setlist in the meantime,
  a message appears instead of silently overwriting it.
- **Vocals:** every setlist from the editor appears directly in the live views. Vocals, Metronome, Keyboard and Practice list the next gig first,
  then the later ones, then the past ones with the latest first; CSV setlists have no date and come last.
- **To the repertoire and back:** “♫ Repertoire” in the header opens the repertoire; the setlist is saved first.
  There, “← Setlist” leads back to the same setlist, also after a detour to lyrics or sheet music. If you did not come from a
  setlist, you see “☰ Setlists” instead.
- **Printing:** print versions Normal, Stage, Mixer (landscape), Lights, Large, Drums and GEMA (the German performing rights society; every work once, only those “relevant for GEMA”, with the original title if there is one);
  “Print / save as PDF” uses the browser. The header has the name of the setlist, the gig and the length (with padding).
  Default columns: Normal = #, title, singer (black), pitch, guitar tuning, key · Stage = title, guitar tuning, key, starts ·
  Mixer = #, title, singer (black), guitar tuning, solos / info (“!!!” on red), reserve (with a legend of the singers) ·
  Lights = #, title, reserve, stage lights · Large = title, guitar tuning · Drums = title, BPM · GEMA = #, artist, title.
  Text size per print version with A−/A+ (saved for everyone, roles setlist/admin;
  Stage, Large and Drums start larger). Titles are in the print color of the singer (`person.print_color`, darker than on
  stage), duet/all orange; both can be changed, under People and, for duet/all, under Lyrics colors.
- **Columns of the print versions:** “Columns” in the print view opens the list of columns of the chosen version. Ticks
  show or hide columns, the handle ⠿ (or the arrow keys) moves them; the preview follows
  at once. The title is always visible, GEMA is fixed. Saved per print version and band for all setlists
  (`app_setting` “print.columns”, roles setlist/admin); “Restore defaults” brings back the default columns.
  A message appears if the table does not fit the width of A4.

## Repertoire (`#/songs`)

The repertoire as a table and a form for editing, directly on the database.

- **Table:** title/artist, genre, length, 1st and 2nd singer with pitch, guitar tuning (colored), key, starting note, starts,
  solos / info, suitable for acoustic, BPM, year, lyrics/MP3. Tap a column to sort. Search over title, artist, singer and info (“/” jumps
  to the search field, Enter opens the first match), filter by genre, singer, status (in the repertoire / no longer) and type.
  Column filters as in Excel or Google Sheets: “▾” in the column heading opens the values of the column (with count, search,
  “(Select all)”, A→Z/Z→A). Active filters are marked blue, “× Clear column filters” resets them all.
- **Columns:** “Columns” at the top opens the list of columns, see [Columns of the tables](#columns-of-the-tables).
- **Editing in the table** (button at the top, roles repertoire/admin): the cells become input fields as in a
  spreadsheet. Title, variant (to the right of the title), artist, pitch, key, starting note (1st singer above, 2nd below), starts, solos / info, BPM and year are text, the length uses the
  same picker as the target length (minutes:seconds), guitar tuning and genre are lists (“+ new genre …”
  for a new one), 1st and 2nd singer are chosen from the singers of the band and the combinations already in use,
  plus All/?/no vocals (“–” removes the singers; substitutes only in the form). Every cell is saved as soon as you leave it (Enter, Tab, click elsewhere): green
  border = saved, red = not saved, with a message at the top. Enter/↓ jumps to the row below,
  Shift+Enter/↑ to the one above, Esc reverts the input. Title, artist, genre, year and BPM apply to all versions
  of the song. “›” at the start of the row opens the form with all fields and ends editing in the table.
- **Editing a song** in the side panel (a full page on tablet/phone): work (artist, title, genre, year, BPM,
  GEMA details; applies to all versions), version (variant, length, starts, solos, stage lights,
  comment, in the repertoire), singers in order of preference (1st singer, 2nd singer, …), each with its voices in order
  (1 = lyrics white, 2 = cyan; the singers of the band are offered, substitutes can be unfolded under “▸ Substitutes”) or
  “All”/“?”/“no vocals”, guitar tuning as a list, which substitutes can play it, fixed transitions, lyrics in the app, and file names for
  lyrics and MP3. Save with the button or Ctrl+S; unsaved changes are not lost when you switch songs.
  Title and × stay at the top while scrolling; next to “Save” at the bottom, “Close” closes the side panel.
- **From the song to its setlists:** “Used in … setlists” at the top of the side panel unfolds the setlists with this version,
  newest gig first, with the set the song is in. A tap opens the setlist; “← Setlist” in the repertoire leads back to it.
- **The title in repertoire and setlist** is formed automatically from title and variant (“Angels” + “L” = “Angels (L)”) and is
  read-only in the form. Changing the title renames all versions of the song. Every title exists only once per band;
  two different songs with the same name need a variant to tell them apart.
- **Undo and redo:** buttons at the top or Ctrl+Z and Ctrl+Y (also Ctrl+Shift+Z), up to 100 steps. Applies to all of your
  own changes to songs, including deleting and changing several songs at once, until the page is reloaded or the
  server restarted. While typing in a field, Ctrl+Z first reverts what you typed. Only what
  the step changed is reverted; if somebody has changed the same value in the meantime, it stays and a message appears.
- **“+ Song” with the artist and title of an existing song** adds another version of it. Fields of the work left empty keep their values.
- **Changed by somebody else:** if the song, or its work through another version, has been changed since the form was opened,
  a message appears instead of overwriting the change.
- **New version** copies a song as another version of the same work (e.g. “Angels (Acoustic)”).
- **Deleting** is only possible while the song is in no setlist; otherwise set it to “no longer in the repertoire”.
  A popup asks first, as it does for setlists, lyrics, sheet music, uploaded files and users.
- **Select and deselect:** a click on a row selects the song and opens it, another click on the same
  row deselects it. If several songs are selected, only the clicked one is deselected.
- **Several songs at once:** Ctrl+click (one by one), Shift+click (range), checkboxes, Ctrl+A (all visible)
  or press and hold on a tablet; after that every tap selects more songs. A bar at the bottom shows the number,
  “Select all visible” and “Clear selection”. In the side panel (tablet: “Edit …”) you can set, for all
  selected songs, which substitutes can play them, “in the repertoire”, suitable for acoustic, starts, genre, type and
  GEMA; fields with “do not change” stay. “Delete” removes all that are in no setlist and names the others.
  Typical for a new substitute: filter “Substitute …” → name → “still open”, select songs, set “Yes”.
- **Keyboard in the table:** ↑/↓ move (from the search field ↓ leads into the table), space = select/deselect the song,
  Shift+↑/↓ = range, Enter = open the form, Esc = clear the selection.
- Everyone signed in may view, only the roles repertoire and admin may edit. Every change is recorded in `change_log`.

To try it out: `go run . -demo` fills an empty database with a small demo repertoire.

## People (`#/people`)

The band and its substitutes with roles and colors. Members with a role but none for vocals only play: they appear in the line-up of the gigs, not as singers. The page applies to the whole app and has its own
tile on the overview; buttons in the repertoire and in the lyrics colors lead here.

- **Band/substitute, active, roles:** if someone has left, switch “active” off so that the history is kept.
- **Delete a substitute:** also removes them from the repertoire (singer, readiness) and from past gigs and setlists. A singer variant
  nobody is left to sing goes as well. Not possible while the substitute is planned for a gig of today or later, or one without
  a date; cancelled gigs do not count. A linked user account is locked. “Undo” brings the person and all entries back, only the account stays locked.
- **Delete a member:** the button is only shown for members without entries in songs, gigs or lyrics (colors by person), for
  example someone added by mistake. “Undo” brings the person back.
- **Screen color** (`person.color`): applies to setlists, repertoire, lyrics and the stage.
  Singers with a color get a button in the lyrics editor.
- **Print color** (`person.print_color`): title color in the print versions; without one the screen color is used.
- **E-mail** (`person.email`): for the invitations to confirmed gigs, see [Google calendar of the band](#google-calendar-of-the-band). Only visible to those who may edit people.
- **Saving:** at once after every change. Undo and redo work as in the repertoire, also for colors; each page
  only reverts its own changes.
- Everyone signed in may view, only the roles repertoire and admin may edit.

## Lyrics (`#/lyrics`)

The lyrics are stored in the database (table `lyrics`) and edited in the app, also on a tablet.
DOCX files are only a source for the import.

- **Import:** on the first start with an empty lyrics table, all `*.docx` files from the folder `lyrics` of the band are imported
  and assigned to the versions by the file name in the repertoire. Later: button “Import DOCX lyrics”.
  Existing lyrics are never overwritten.
- **Color conventions:** in the editor all lyrics have the switch “Voices / People”.
  - *Voices* (default): lead voice white, second voice blue, duet green, all pink (no button),
    audience orange, instructions yellow.
  - *People* (when everyone sings): several voices white, and one button per singer with a color.
  - Labels, colors and buttons of the voices are set under `#/lyrics/colors`, the colors of the singers under
    `#/people`.
  - The role is stored (`data-voice="duet"`, `data-voice="p3"` …), not the color: a changed color
    applies to all lyrics at once.
- **Formatting:** also free colors from DOCX (e.g. orange strumming arrows in chord lines), text size,
  bold/italic/underline, chord font (fixed width), alignment, tabs. The toolbar shows
  the format at the selection. Sanitized HTML is stored (see `internal/richtext`).
  From DOCX, the colors of the convention become voices (white, cyan, green, pink, orange, yellow); other colors stay colors.
- **Saving:** automatically after every change. If another device has changed the lyrics in the meantime, the editor asks
  which version should apply. Pasting from other apps only takes the text.
- **Assignment:** lyrics can belong to several versions (“Angels” and “Angels (L)”), and a version can have several lyrics,
  for example one for a single singer, one for the duet and one for all. Assign them in the lyrics editor or in the side panel of the repertoire.
  - A single text applies to all singer variants of the song.
  - From two on, choose the text for each singer variant in the side panel, under its singers; the song can only be saved there when all have one.
  - Setlist, “Vocals”, “Practice” and offline copies use the text of the singer variant that is chosen in the setlist or follows from who is there.
  - Until a choice is made, the text assigned first applies, and repertoire and setlist show “Choose lyrics”.
- **Deleting:** “Delete” in the list or at the bottom of the editor, after a confirmation. This cannot be undone; the song versions stay.
- **Access:** tile “Lyrics” on the overview; in setlists and repertoire every song with lyrics
  has a “Lyrics” link. The back button of the lyrics editor then leads back to the setlist or the repertoire.
- **Vocals** looks for lyrics by title (“Title, Artist”), first in the database, then as DOCX.
  Reload setlists saved offline with “Update offline copy” so that changes reach the device.
- The roles `admin` and `repertoire` may edit, everyone may read.

## Sheet music and Keyboard (`#/sheets`, `#/keyboard`)

Sheet music and notes for the keyboard player. **Sheet music** is the list with the editor, **Keyboard** the live view: same
controls as “Vocals”, but with sheet music instead of lyrics. It only stops at songs with sheet music (marked ♩ in the list) and at breaks.

- **Import:** “Import DOCX sheet music” uploads one or more DOCX files from the device. Existing sheets are never overwritten.
  New ones are assigned to the versions by file name (“Title, Artist”, “Artist - Title” or just the title if it is unique).
  Text, formatting and images (PNG, JPEG, GIF, WebP, also cropped) are imported. Tables become lines with tabs, text boxes normal
  lines; drawn shapes and EMF/WMF images are missing. After the import the app says what is affected. Dark text is lightened for the black background.
- **Editor:** as for lyrics, without voices and people, but with text color and images (button, paste or drop;
  tap an image, then A−/A+ for its size).
- **Deleting:** as for lyrics, in the list or in the editor.
- **Page format** “Landscape” or “Portrait” per sheet: the page is scaled to the width of the screen; landscape shows more at a glance on a tablet.
  The import uses the format of the DOCX file.
- **White background:** sheets are shown on black like the lyrics. The switch “White background” in the editor or in the list turns a
  sheet to white, “Background of all sheets” above the list turns all of them at once. White text becomes black, light colors such as yellow get darker; the stored text keeps its colors.
  The setting is stored per sheet for the whole band; new and imported sheets start on black. Setlists saved offline take it over
  when they are opened with a connection.
- **Key and transposing:** every sheet has the key it is written in. It is played in the (sounding) key of the singers
  who sing it in the setlist. “Keyboard” shows the difference in semitones (“Transpose −2”), also 0, so that a value from the previous song is reset,
  and “?” if one of the two keys is missing or one is major and the other minor. A song can have several sheets: the one with the smallest transposition is shown.
  When assigning, a sheet without a key takes over that of the song if all its singers have the same one. Pitch and guitar tuning do not matter, they are already part of the key.
  Spelling follows the German convention: “Gm” or “g”, “Eb” or “Es”; B and Bb are the same note, a semitone below H (`internal/keys`).
- **Offline:** “Save offline” in Vocals, Metronome and Keyboard loads the setlist, lyrics and sheet music including images.
- CSV setlists have no sheet music and are therefore missing under “Keyboard”.
- Stored in the tables `sheet`, `arrangement_sheet` and `sheet_image` of the band database. The server deletes images that no sheet needs any more at startup.

## Practice: MP3s of the setlist (`#/practice`)

The MP3s are uploaded in the app (see [Audio](#audio-recordings-of-the-songs-audio)) or stay where they are, for example in a Nextcloud: the container
mounts the music folder read-only (`SV_MUSIC_DIR`), nothing is copied. Which of its subfolders is the MP3 folder of the band
is chosen by an administrator under “Bands”.

- **Linking:** at startup, every 10 minutes and with a button on the page, the server looks for the file of every song
  by the MP3 name from the repertoire (`media_file.legacy_ref`): first as a path in the MP3 folder
  (`XMAS Songs/Hallelujah - Pentatonix -1HT`), otherwise by file name in all subfolders (the folder closest to
  the root wins, so `Angels - Robbie Williams.mp3` before `Lite/Angels - Robbie Williams.mp3`). Upper/lower case
  and `.mp3` do not matter. New files show up by themselves, deleted ones count as missing again.
  “Practice” lists songs without a matching file. Which files belong to a song is set under “Audio”.
- **Player:** every setlist from “Setlists” has “Practice” (overview, setlists). Songs are played in
  setlist order, songs without MP3 and breaks are skipped. Back/next, seeking, volume (50% at first, remembered per device), repeating a song;
  “Lyrics” shows the lyrics of the current song. On a phone, the lock screen, notification, headphone and
  car buttons work through the Media Session API. The player remembers song and position for each setlist.
- **Recordings:** if a song has several recordings (see “Audio”), buttons under the title switch between them, at the same place in the song.
  Without a choice the recording at the pitch of the setlist plays: if the singers of the song have “-1HT” there, the one with “-1HT” in its name in the app or
  in its file name. An original without such a note counts as unshifted, and so does “Capo 1” alone. An empty pitch means the original only if other singers of the song have one.
  If no recording fits, the default one plays, and the player says so. Karaoke, rehearsals and second voices are only picked if the default is of that kind.
  A choice holds for the song at this pitch on this device. A setlist saved on the device keeps its recordings until “Update offline copy”; the player tells when others would play.
- **Passage** (`⇄ Passage` in the player): “Start here” and “End here” mark a part of the song at the current position, which then repeats, also with
  the screen locked. “−” and “+” move an end by half a second. With a name it can be saved; saved passages are buttons that jump to the
  passage and repeat it, a second tap stops that. Everybody has their own passages. They belong to the song and apply to all its recordings, so in a recording with
  another length they may be off. Repeating works offline, saving needs a connection. API: `/api/practice/marks`.
- **Save offline** (in the list and in the player) loads the setlist, lyrics and the MP3s of the setlist onto the device (Cache Storage of the browser), of each song the chosen
  recording, with “all recordings” all of them;
  they are then played from there, also without a network. “Update offline copy” only fetches changed or new files
  (the URL contains the file version), “Remove from device” deletes MP3s that no other saved setlist needs.
- API: `GET /api/media/<id>` (with range requests for seeking, everyone signed in), `GET /api/media` (status),
  `POST /api/media/scan` (repertoire/admin), `GET /api/media/files` (files to choose from).

### Player apps and Android Auto

The Setlist-Manager has its own [Android app](android.md): it can switch between recordings and repeat passages, on the phone and in Android Auto.
Everybody can download it under **My account → Android app** once an administrator has uploaded it there.

Apps for Subsonic servers can play the setlists, for example [Tempus](https://github.com/eddyizm/tempus) with Android Auto. The server
speaks the read-only part of that protocol under `/rest/` (`internal/server/player.go`), JSON only.

1. **My account → Player app and Android Auto → Create password.** The page shows server, username and password for the app.
   The password is random, separate from your own and only opens the recordings.
2. Install Tempus from its [releases on GitHub](https://github.com/eddyizm/tempus/releases): the file `app-tempus`, because the version
   on F-Droid has no Android Auto. Sign in there with the three values.
3. In the settings of Android Auto tap “Version” ten times, then in the menu “Developer settings” allow **Unknown sources**. This is
   needed for every app that does not come from the Play Store.

| In the app | is |
|---|---|
| Playlist | a setlist in its order, reserve included, with the recordings “Practice” plays, at the pitch of the setlist; without songs that have no MP3 |
| Playlist “… – Second voice”, “… – Karaoke” … | all recordings of that kind in this setlist, for the gigs to come and the latest one |
| Playlist with your exercises | what you uploaded under [My exercises](#my-exercises), first in the list |
| Album | all recordings of one kind (original, transposed, karaoke …) of the songs in use |
| Artist | the band |

- Everyone hears what they may open in Setlist-Manager: their assigned bands, substitutes only their own setlists.
- The app shows the lyrics of the song on the phone, without the colors. If a song has several lyrics, the first one.
- Setlists cannot be changed in the app. A recording chosen for a song under “Practice” only applies in the browser.
- For playing without a network, download the setlist in the app. If a file is replaced later under the same name, download it again there.

### My exercises

Under **My account → My exercises** everybody can upload audio files of their own, for example to warm up the voice, rename them and put them in order.
They appear as one playlist in the [Android app](android.md), in Android Auto and in player apps. The playlist has the name you give it there.

- Only the account they belong to can see, hear and change them. The server refuses everybody else, administrators included. Whoever has access to the
  server itself can of course read the files.
- At most 500 MB per user. Deleting a user deletes their exercises.
- The files are in `data/exercises`, titles and order in `data/users.sqlite` (`internal/accounts/exercises.go`, `internal/server/exercises.go`).
- They do not appear under “Practice”, because they belong to no band, and passages in them can be repeated but not saved.

## Audio: recordings of the songs (`#/audio`)

A table of the repertoire with one column per kind of recording: **original**, **transposed** (the original in the key of the band),
**rehearsal/gig**, **karaoke** and **second voice**. A cell can hold several recordings.

The title stands on the left, so the columns only show what else the file name says: the pitch and what is in round brackets (“Live”, “Short”, “-1HT”),
otherwise “Original”. Rehearsals and gigs say which of the two they are, by the file name or its folder. Hovering over a recording shows the whole file name,
and so does the player bar. A name given to the recording with “⋯” is shown instead.

The files come from two places, one of them is enough:

- **In the app:** uploaded here or taken over from the MP3 folder (“Bands” → “Take over MP3s”), stored in the folder `audio` of the band
  (`data/bands/<id>/audio`). They can be renamed and deleted on this page, and their ID3 tags changed.
- **MP3 folder** (chosen under “Bands”), for example in a Nextcloud: the app only reads it. Rename and delete those files where they are.

- **Listening:** tap a recording to play it in the bar at the bottom. Another recording of the same song goes on at the same place, to compare them.
- **Assigning** (repertoire/admin): “+” in a cell chooses a file, “⋯” changes kind, name and default or removes the recording from the song.
  “Files without a song” lists everything not assigned yet, with suggestions by file name (“-1HT”, “Karaoke”, “Zweitstimmen” in the name or folder),
  which can be taken over one by one or all at once; “Assign …” there takes one or several songs. Undo and redo work as in the repertoire.
- **File names:** “Title - Artist.mp3” or “Artist - Title.mp3”, both as in the repertoire. An addition tells the kind, best in brackets behind the title,
  because it then is in the title of the ID3 tags too. It may also stand at the end of the name or be the name of a subfolder (not the pitch).
  German and English additions both count, whatever language the app is in. “File names …” above the table (repertoire/admin) shows these rules in the app.

  | Kind | Addition | Example |
  |---|---|---|
  | Original | none | `Angels - Robbie Williams.mp3` |
  | Transposed | `-1HT`, `+2HT` | `Angels - Robbie Williams -1HT.mp3` |
  | Rehearsal/gig | `Rehearsal`, `Gig`, `Probe`, `Proberaum`, `Auftritt`, `Mitschnitt` | `Angels (Rehearsal 2026-05-12) - Robbie Williams.mp3` |
  | Karaoke | `Karaoke`, `Playback`, `Backing Track`, `Instrumental` | `Angels (Karaoke) - Robbie Williams.mp3`, `Karaoke/Angels - Robbie Williams.mp3` |
  | Second voice | `Second Voice`, `2nd Voice`, `Single Voice`, `Harmony`, `Zweitstimme`, `Einzelstimme`, `Stimmen` | `Angels (Second Voice Anna) - Robbie Williams.mp3` |

  What else stands in the brackets of a rehearsal or second voice (“2026-05-12”, “Anna”) becomes the name of the recording. For rehearsals, karaoke and second
  voices the title is enough (`Angels (Karaoke).mp3`), if only one song in the repertoire has it; the artist in the ID3 tags then comes from there. “Live” does not count
  as a gig, because it is usually a published live version.
  Versions of a song keep their own addition: `Angels (Acoustic) (Karaoke).mp3`. If the repertoire has no such version, the song without a version is
  suggested, without the artist only for common additions such as “Duet”, “Acoustic” or “Live”.
- **One file for several songs**, for example two versions of a song: “⋯” at the recording → “Use for other songs too …”, then tick the songs.
  Or “+” at the other song, which also offers the files other songs use. Kind, name and default are set per song; the file is there only once.
- **Songs no longer in the repertoire:** the list next to the search shows the songs in the repertoire, those no longer in it, or all. Their recordings can be played, assigned and
  changed like the others. When a file is assigned to songs they stand at the end of the list, marked as such, and they are suggested for a file if no song in the repertoire fits.
- **Uploading** (repertoire/admin): “Upload MP3s” takes several files at once (MP3, M4A, AAC, OGG, OPUS, WAV, FLAC, up to 200 MB each); they
  then are among the files without a song, with suggestions. “+” in a cell uploads a file for this song right away. If the name is taken by another file, a number is added.
- **Renaming and deleting** an uploaded file: “⋯” at the recording or in the list of files. The songs keep a renamed file.
  Deleting takes the file away from all its songs and cannot be undone.
- **ID3 tags** (repertoire/admin), for player apps and car radios: title and artist in the MP3s come from the file name. “Angels - Robbie Williams -1HT.mp3”
  gets the title “Angels -1HT” and the artist “Robbie Williams”. Whether the title or the artist comes first is told by the repertoire, and if that does not help by the other files of the band.
  - **New files:** files that are uploaded or transposed in the app get their tags by themselves. When a file is renamed, the tags follow, unless someone has given it others.
  - **Files that are there:** “ID3 tags …” lists all MP3s whose tags differ from their name, with the tags so far and the new ones, and sets the chosen ones in one go.
  - **By hand:** “⋯” at the file has fields for title and artist.
  - Only title and artist are changed; album, cover and all other tags stay, and so does the audio. This cannot be undone. It works for MP3s in the app, not for
    other file types and not for the MP3 folder. Files that come from the Nextcloud keep their tags until they are set here. Changed files are carried over to the Nextcloud.
- **Transposing** (repertoire/admin): “+” in the column Transposed → “Make it from the original …”, or “⋯” at any recording that is not transposed yet.
  The pitch of the singers in the repertoire (“-1HT”) is suggested. The server makes a new MP3 (256 kbit/s) with the same speed and adds it to the song;
  that takes a few minutes, one recording after the other. The recording it is made from stays as it is. Jobs that wait are lost if the server is restarted.
  This needs the programs [Rubber Band](https://breakfastquay.com/rubberband/) (`rubberband`) and [LAME](https://lame.sourceforge.io/) (`lame`). They are in the Docker image; without them the app
  says so and does not offer transposing. M4A and AAC files cannot be transposed.
- **Default (★):** the recording “Practice” plays if none has the pitch of the setlist. The MP3 a song had before there were several recordings is its default.
- The repertoire shows only the original of a song.
- Stored in the table `recording`; the default is `arrangement.audio_file_id`.
- API: `GET /api/recordings`, `GET /api/recordings/unassigned`, `POST /api/recordings`, `PUT` and `DELETE /api/recordings/<song>/<file>`;
  uploaded files: `POST /api/media/files?name=<name>` (the body is the file), `PUT /api/media/files` (`path`, `name`, optional `tags` with `title`, `artist`), `DELETE /api/media/files?path=<path>`;
  ID3 tags: `GET /api/media/tags` (all, or `?path=<path>`), `POST /api/media/tags` (list of `path`, `version`, `title`, `artist`);
  transposing: `POST /api/recordings/<song>/<file>/transpose` (`semitones`, `default`), `GET /api/transpose` (waiting, running and just finished);
  sync with the Nextcloud: `POST /api/media/sync` starts it, `GET` tells how far it is.

## Controls on stage

| Key (a PageFlip pedal sends WASD) | Effect |
|---|---|
| D / → / Page Down | list → lyrics of the current song → list with the next song → … |
| A / ← / Page Up | lyrics → list; in the list: lyrics of the previous song |
| W / ↑ and S / ↓ | scroll |
| Esc | back to the list |
| + / − | larger / smaller text (list or lyrics, whichever is visible) |

On a tablet or phone without a foot switch: swipe left = next (like D), swipe right = back (like A),
double tap on the lyrics = back to the list. Swiping vertically scrolls as usual.
Tapping a song opens its lyrics, “← Setlist” at the bottom left (or tapping “Now:”) leads back to the list,
“Next:” moves on. “A−” / “A+” at the top right change the text size in steps of 10% (50 to 300%),
separately for list and lyrics; line height and spacing grow along. The setting
applies per device and is remembered, also offline.
At the top: clock, remaining time up to the reserve (without songs marked as reserve), ETA.
Breaks from the editor are stops of their own with a break card instead of lyrics. The lyrics view also shows the time since the start of the song. The screen stays on (Wake Lock).

In Vocals, Metronome and Keyboard every singer has their own color in the singer column, the “&” between them is neutral.
The title of a duet is divided in the colors of its singers, without “(Duet)” or “(Duett)”, and “Duet” follows it. Several singers without the duet
mark in the repertoire (lead voice and backing vocals) keep the title in the color of the first one.

### Columns of the live views

“Columns” at the bottom of the setlist in Vocals, Metronome and Keyboard opens the list of columns of this view. It works like the one of the
print versions: ticks show or hide columns, the handle ⠿ (or the arrow keys) moves them, “Restore defaults” resets them.

- Default columns: Vocals = title, singer, pitch, guitar tuning · Metronome = title, singer, BPM · Keyboard = title, singer, key, transpose.
- The title and the notes about missing data are always visible. If the choice differs from the default, the columns have headings.
- Saved per view and band for all setlists and devices (`app_setting` “stage.columns”). The roles setlist and admin may change it,
  only with a connection to the server.
- Other devices take over the choice when they next open a setlist; without internet the last one loaded applies.
- If there are more columns than fit on the screen, they become narrower; on a phone it is better to choose only a few.

### Columns of the tables

“Columns” at the top of the repertoire and the gigs works the same way: ticks show or hide columns, the handle ⠿ (or the arrow keys) moves them,
“Restore defaults” resets them. The list opens next to the table and closes an open form.

- The title or occasion is always visible. Hiding a column in the repertoire also clears its filter and the sorting by it.
- Saved per table for the whole band, together with the live views. Whoever may edit the table may change it: the roles repertoire/admin and setlist/admin.
- Next to an open form and in narrow windows, less important columns are left out as before; the list names those of the repertoire that do not fit.
  On the phone, the gigs are cards: added columns appear there as lines with their name.

### Missing lyrics, sheet music and BPM

Every live view shows whether its data is missing for a song in the setlist: lyrics (`#/vocals`), sheet music (`#/keyboard`) or BPM (`#/metronome`).

- **List of setlists:** below every setlist “✓ … complete” or the affected songs by title.
- **Setlist:** a label at the song (⚠ on a phone) and the number in the footer; tapping the number jumps to the next affected song.
  If the data is missing for all songs, only the footer says so.
- **Song:** a label at “Next:” if something is missing for the following song.
- Reserve counts, “Not today” and fillers (“!…”) do not. A tempo set on the device counts as present in the metronome.
  Medleys (type “Medley” in the repertoire) may have no BPM.
- For setlists saved offline, the data on the device counts. If the server has more in the meantime, the list asks for “Update offline copy”.

**Changed setlists:** if a setlist saved offline has been changed on the server since, the list says so, and with a connection
the live view shows “Setlist changed – update” in its footer. Nothing changes by itself during a gig; tapping the button
loads the current state and stays at the same song.

## Metronome (`#/metronome`)

The live view for the drummer, meant for a tablet in landscape format: same setlist, same controls (swipe, double tap,
foot switch D/A, “← Setlist”, A−/A+), but with the tempo of each song in the list and a metronome instead of the lyrics.
It stops at every song, also without lyrics, and at breaks; fillers (“!…”) are skipped.

- **Tempo** comes from the repertoire (BPM). −/+ (hold = fast) and “Tap” change it, 10 to 400 BPM. A changed tempo
  is yellow, is remembered for this song on this device and can be reset to the repertoire with “↺”. If
  the tempo in the repertoire changes, the new one from there applies again. Songs without BPM show “–”.
- **Lights:** one per beat. Tapping cycles accented → normal → muted.
- **Start/stop** with the large button, W/S, ↑/↓ or space. The click stops when you leave the song.
- **Time signature and rhythm** (per song and device): 1/4 to 5/4, 7/4, 3/8, 6/8, 9/8, 12/8; quarters, eighths, triplets, shuffle, sixteenths.
  In the eighth-note meters the tempo counts dotted quarters. The repertoire has no time signature; the default is 1/4 (every beat the same).
- **For all songs on the device:** sound (tap to hear it), volume, click off (lights only), stop after 1 to 16 bars
  (count-in), start as soon as a song is opened (default) or wait for the start button.
- The click is scheduled ahead on the clock of the sound card (Web Audio) and needs no files. “Save offline” is shared with “Vocals”.
- CSV setlists contain no tempo; use “Tap” or −/+ there.

## Column widths

In the tables of Repertoire, Gigs, Audio, Fees and the print versions the right edge of a column heading can be dragged to make the column wider or narrower.
A double click on the edge gives the column its automatic width again, “↔ Reset column widths” does that for the whole table.

- **Repertoire, Gigs, Audio, Fees:** the other columns keep their width; a table that gets wider than the window scrolls sideways. Saved on the device, because
  screens differ. The table next to an open form and the table while editing it in place have their own widths, and so has the
  fees table of one musician. Printing the fees does not use them.
- **Print versions:** the table stays as wide as the page, so the columns to the right give or take, and no column gets narrower than its longest word.
  Saved in percent per print version and band (`app_setting` “print.widths”, roles setlist/admin); others change them for their own printout only.

## Several bands

Every band has its own database with repertoire, people, lyrics, colors, gigs and setlists.
Every band is a folder under `data/bands`. The first band of a new installation is in `first-band`.

```
data/bands/first-band/setlist.sqlite  first band
data/bands/second-band/setlist.sqlite   another band
data/bands/second-band/audio            MP3s in the app
data/bands/second-band/lyrics           optional: DOCX files for the first import
data/users.sqlite                       users of all bands
data/exercises                          exercises of the users, see My exercises
data/android/setlist-manager.apk        optional: the Android app, see docs/android.md
```

- The folder name is the fixed ID (`a-z`, `0-9`, `-`), the displayed name is stored in `app_setting` as `band.name`.
  Folders copied by hand are recognized when the server starts.
- Administrators manage the bands under `#/bands` (button “Bands” on the overview), without a restart:
  - **Create** makes a folder with an empty database. The ID is formed from the name (“Die Ärzte” → `die-aerzte`)
    and is never used twice, not even after deleting.
  - **Rename** only changes the displayed name; folder, address, users and setlists saved offline stay valid.
  - **MP3 folder** chooses a subfolder of the common music folder (`SV_MUSIC_DIR`), without a restart. Several bands may use the same one.
    After files or folders were moved or renamed there, choose the folder again. The button is disabled while the music folder is missing or empty.
    It is stored in `app_setting` as `media.folder`, relative to the music folder. Without one the band only has the MP3s uploaded in the app
    (and files put into `<band folder>/media` by hand).
  - **Take over MP3s** copies all files of the MP3 folder, with their subfolders, into the folder `audio` of the band. After that all MP3s of the band are
    in the app and it has no MP3 folder any more. The MP3 folder is only read. MP3s that songs use and that lie elsewhere in the music folder (moved, or in the
    folder of another band) are recognized by their file name and copied too. It runs in the background; the songs only change to the copies when all of them are there. If
    it fails or the server is restarted, everything stays as it was, and starting it again goes on with the copies made so far.
    The files need the same space once more, also in backups of the data folder.
    API: `POST /api/bands/<id>/import` starts it, `GET` tells how far it is.
  - **Nextcloud** syncs the MP3s of the band with a folder of a Nextcloud, see [below](#syncing-the-mp3s-with-a-nextcloud). The button is only there with
    an account in the settings (`SV_NEXTCLOUD_URL`).
  - **Google calendar** connects the band with its calendar, see [below](#google-calendar-of-the-band). The button is only there with
    a Google app in the settings (`SV_GOOGLE_CLIENT_ID`).
  - **Rehearsal room** is the address of the rehearsal room, for the [mileage log](#mileage-log-logbook).
  - **Delete** asks for the name as confirmation and moves the folder to `data/bands/_geloescht/<id>_<time>`.
    It can be restored under “Deleted bands”. The data is only gone for good once this folder is deleted
    by hand. MP3s in the music folder are not touched.
  - The first band can be renamed but not deleted. Which one it is, is stored in `users.sqlite`; apart from its address (see API) it is a band like the others.
- If there is more than one band, the overview shows a choice at the top, and every tool names the band in the “Overview” button.
  The band is part of the address (`/?band=second-band#/songs`); without it the last one used is opened.
- API: `/api/…` is the first band, `/bands/<id>/api/…` another one, `/api/bands` returns the bands of the user.
- Setlists, lyrics and MP3s saved offline are kept apart by band on the device too.
- On every request the server checks whether the user may open the band, see [Users and rights](#users-and-rights).

## Users and rights

Users apply to all bands and are therefore stored centrally in `data/users.sqlite` (`internal/accounts`), not in the band databases.
Administrators manage them under `#/users` (button “Users” on the overview).

| Right | may |
|---|---|
| **Administrator** | everything in their own bands; also manages all users and bands, as the only one |
| **Edit setlists** | gigs and setlists of their own bands |
| **Edit repertoire, lyrics and sheet music** | songs, people, lyrics, sheet music, colors of their own bands |
| **See the fees** | fee and admission of the gigs and the page [Fees](#fees-fees); whoever also edits setlists may change them |
| no tick | view their own bands, Vocals, Metronome, Keyboard, Practice |
| **Substitute** | the gigs and setlists they are entered in as a substitute (Setlists, print versions, Vocals, Metronome, Keyboard, Practice) and all recordings (Audio), view only |

- Every user gets one or more bands assigned, with the same rights in all of them. This also applies to administrators: they only open the bands assigned to
  them, and may have none at all to manage only users and bands. Whoever creates a band gets it assigned. The account of a substitute has exactly one band. Changed rights apply at once.
- When updating from a version in which administrators saw all bands, they are assigned all bands once, on the first start.
- For a substitute, create a user and choose the person under “Substitute (from “People”)”. As soon as this person is entered as a substitute
  in a setlist, the user sees it, with the lyrics and sheet music of its songs; when removed, it is gone again. The setlist editor is view only for them and has no
  song list. The server refuses all other setlists and hands out only the songs of their own ones from the repertoire. A copy already saved offline stays on the device.
- The first administrator comes from `SV_AUTH_USER`/`SV_AUTH_PASSWORD`. Without `SV_AUTH_PASSWORD` there is no login; the app is then only available on that PC itself, not from the network.
- The last active administrator can neither be blocked nor deleted. Without a login this does not apply, all users can be deleted then.
- To try out a user on a PC without a login, set `SV_AUTH_PASSWORD` for one start and sign in as that user, best in a private browser window.
  Started without it again, the app has no login as before.
- Vocals, Metronome, Keyboard and Practice show setlists saved on the device without a login and are never covered by the
  login window. In the other tools it appears on top of the page; afterwards you continue where you were, without losing input.

## CSV format

Setlists can also be uploaded as CSV for the live views: columns `SongName, Singer, Tune, Guitar, Duration,
Reserve, LyricsFileName`. Delimiter `;`, `,` or tab, UTF-8 or Latin-1.
Rows with `LyricsFileName = Lyrics Link` are section headings (e.g. “Set 1”),
songs starting with `!` are fillers (skipped by “Next”).
Lyrics are looked up as `<LyricsFileName>.docx` in the lyrics folder.

## Syncing the MP3s with a Nextcloud

All MP3s of a band are in the app; a folder in a Nextcloud can be kept the same, for example to have them on a phone or to add files there. The app uses WebDAV,
so the Nextcloud may be on any server.

1. In the Nextcloud under **Settings → Security**, create an app password. Enter address, user name and app password as `SV_NEXTCLOUD_URL`,
   `SV_NEXTCLOUD_USER` and `SV_NEXTCLOUD_PASSWORD` and restart the app.
2. If the band still has an MP3 folder: “Bands” → **Take over MP3s**.
3. “Bands” → **Nextcloud** → choose the folder. Every band needs one of its own.

- **Both directions:** new, changed, renamed and deleted audio files are carried over, with their subfolders. Changes in the app are sent within seconds, the Nextcloud
  is asked every 5 minutes, or at once with **Sync Nextcloud** at the band under “Bands” (administrators) and on the page “Audio” (repertoire/admin). Songs keep files that are renamed or moved within the folder. Other files in the folder are ignored.
- **Deleting** on one side deletes on the other without asking. Files deleted in the Nextcloud by the app are in its trash bin; the app itself has none.
  Nothing is deleted if the Nextcloud cannot be reached or if one side is suddenly empty or gone as a whole.
- **Changed on both sides** since the last sync: both files are kept, the one from the Nextcloud gets “(Nextcloud)” in its name. A changed file wins over deleting it.
- The first sync with a folder brings both sides together and deletes nothing.
- State: “Bands” shows the last sync, files that were left out and errors. What both sides had after the last sync is in `.sync.json` in the folder `audio` of the band.
- API (admin): `GET /api/bands/<id>/cloud/folders?in=<folder>`, `PUT /api/bands/<id>/cloud` (`folder`, empty = off), `POST` syncs now.

## Google calendar of the band

The gigs are written into an existing Google calendar, for example the one the band already enters its absences in. The page **Calendar** (`#/calendar`) shows all its
entries, by month, on the phone as a list by day. Absences are still entered in the Google calendar.

### Setting it up

The app needs a Google app of its own, which costs nothing. The names of the pages are those of the [Google Cloud console](https://console.cloud.google.com/); Google changes them now and then.

1. Create a project, then under **APIs & Services → Library** enable the **Google Calendar API**.
2. Enter who runs the server as `SV_OPERATOR_NAME` (best with the address) and `SV_OPERATOR_CONTACT` (e-mail address) and restart the app. It then has two pages everyone can
   read without signing in: `/about` describes the app, `/privacy` is the privacy policy. See [Privacy policy](#privacy-policy).
3. Under **Google Auth Platform** choose **External** as audience and fill in **Branding**: name of the app, e-mail addresses, home page `https://<address of the app>/about`,
   privacy policy `https://<address of the app>/privacy`, and as authorized domain the domain without subdomain, e.g. `example.com`. The terms of service can stay empty.
4. Under **Audience** click **Publish app**. As long as the app is in “Testing”, Google ends the access after 7 days. If the button is disabled, something is missing under “Branding”.
   A check by Google is not needed for fewer than 100 users.
5. Under **Clients** create a client of the type **Web application** with the redirect URI `https://<address of the app>/api/google/callback`,
   exactly the address the app is opened with. For a PC: `http://localhost:8080/api/google/callback`.
6. Enter client ID and secret as `SV_GOOGLE_CLIENT_ID` and `SV_GOOGLE_CLIENT_SECRET` and restart the app. With Docker, recreate the container.
7. “Bands” → **Google calendar** → **Sign in with Google**, with an account that may change the calendar. The invitations come from this account. Google warns that it has not verified
   the app: **Advanced → Go to …**, then tick all permissions.
8. Choose the calendar. Before anything is written, the app shows how many gigs that concerns and on which of their days there are entries already.
9. Enter the e-mail addresses under “People”.

### What is written

- **Up to three entries per gig:** “On site” until the soundcheck, “Soundcheck” (30 minutes), and the gig with its length, 3 hours if none is entered. Without a start time the gig is an entry for
  the whole day. Titles are in the language of whoever chose the calendar.
- **Title of the gig:** `<status>: <occasion> - <venue> (without <missing people>)`. The address is in the location field, the technology in the description. Fee, admission and notes are never sent to Google.
- **When:** about a minute after the last change to a gig, at most 5 minutes after the first. If Google cannot be reached, the app tries again every 15 minutes. Only gigs from today on are added.
- **Invitations:** as soon as a gig is confirmed, everybody who takes part and has an e-mail address is invited, substitutes too; people “not known yet” are not. Google sends another mail when time, venue, address or
  guests change, not for other changes, and never for past gigs. Guests added by hand in Google and all answers are kept.
- **Gigs confirmed before the calendar was chosen:** their guests are entered without a mail, unless you tick “Also send mails …”.
- **Cancelled and deleted gigs** disappear from the calendar, and Google tells the guests. A cancelled gig stays under “Gigs”; if its status changes back, it is entered again.
- The app only changes entries it created. **Changes made to them in Google** are overwritten with the next change to the gig.

### Good to know

- “Bands” shows the last sync and errors, for example when the access was withdrawn; then **Sign in again**. **Disconnect** keeps the entries in the calendar.
- The access is stored in the database of the band. A copy of the data on another computer only writes into the calendar if the two variables are set there as well, so leave them out for a trial.
- The entries are visible to everyone signed in to the band except substitutes.
- API: `GET /api/calendar?from=<date>&to=<date>`; for admins `/api/bands/<id>/calendar` (`PUT` chooses the calendar, `POST` syncs now, `DELETE` disconnects).

## Mileage log (`#/logbook`)

The trips of a year to rehearsals, meetings and gigs of the chosen band, with the sum of the kilometers and the euros at 30 cents per kilometer. Every band has a log of its own, and everybody with an account has their own,
which nobody else sees in the app, administrators neither. Substitutes and servers without a login have none.

**What it needs**

- The **home address** of the user, under “My account”.
- The **address of the rehearsal room** of the band, entered by an administrator under “Bands” → **Rehearsal room**.
- **Who the user is** in the band. The app recognizes a member with the name of the user; otherwise choose the member at the top of the page.

**Which trips count**

- **Gigs** that are confirmed and where the person is “there” or entered as a substitute. The others are listed too, with the reason why they do not count: cancelled, not confirmed, not there, not known yet.
- **Rehearsals** are the entries of the [Google calendar of the band](#google-calendar-of-the-band) whose title contains “Probe” or “rehearsal”, one per day. Another word can be set next to the address of the rehearsal room.
  Entries that say that the rehearsal is off (“Keine Probe”, “Probe fällt aus”, “cancelled” …) do not count. Without a calendar there are no rehearsals. The app does not store them: what is deleted in the calendar is gone here, too. Changes in the calendar show after a minute at the latest when the page is opened, or at once with **Read calendar again**.
  Bands that share a calendar both list its rehearsals and meetings: set a word per band, or untick the rehearsals of the other band, so that no trip is claimed twice.
- **Meetings** are the entries whose title contains “Meeting”, “Besprechung”, “Weihnachtsfeier” or “Christmas party”; the words can be set in the same place. All of them are listed, but some do not count until you tick them:
  those without a place in the calendar, which are probably online, those whose place is a link or says “online”, and those in the rehearsal room on the day of a rehearsal.
  The kilometers are calculated from home to the place in the calendar. Without an address there (“At Mia’s”), enter them by hand.
- The tick **Driven** takes a trip out, or counts one that does not count by itself.
- Trips count from their day on. Those ahead are marked “still ahead”.

**Kilometers**

- There and back, by the fastest way. For a gig choose the way: **direct** (default), **via the rehearsal room on the way there**, or **both ways**.
- They are calculated with [OpenStreetMap](https://www.openstreetmap.org/copyright): Nominatim finds the addresses, the router of FOSSGIS the way. The services allow one request per second, so the first time takes a while.
  The result is stored in `users.sqlite`, so every address is only sent once. They get addresses, also those of the meetings in the Google calendar, but no names, titles or dates. `SV_DISTANCES=off` turns this off.
- Under each gig is the place that was found. If the map only knows the town, the app says so and tries again after the next start of the server: check the kilometers, or enter a better address for the gig. A field left empty is calculated again.
- **Kilometers entered by hand** always win, for example after a detour.
- After moving house, all years are calculated from the new address. Print a year before you change it.

**Print** gives the trips that count, with name, addresses, destinations and sums; “Save as PDF” in the print dialog makes a file. Whether each trip may be claimed with 30 cents per kilometer driven is for the tax office or a tax adviser to say.

API: `GET /api/logbook?year=<year>&band=<id>` (`&reread=1` asks Google at once), `PUT /api/logbook/trips`, `PUT /api/logbook/bands/<id>`, `GET`/`PUT /api/session/home`, for administrators `PUT /api/bands/<id>/rehearsal`.

## Privacy policy

With `SV_OPERATOR_NAME` and `SV_OPERATOR_CONTACT` the app has a privacy policy at `/privacy` and a page about the app at `/about`, in English and German (`?lang=de`), without signing in. The sign-in window and the overview link to the policy. Name and contact
are visible to everyone there. The text describes what this app does with data, and mentions Google and the Nextcloud only if they are set up; it is in `internal/server/pages/`.
Whoever runs the server is responsible for it: check that it fits, for example if a proxy keeps its own access log. It is not legal advice.

## Configuration (environment variables)

| Variable | Default | Meaning |
|---|---|---|
| `SV_ADDR` | `:8080` | address and port. Without `SV_AUTH_PASSWORD` only the port counts: the app is then only available on the computer itself |
| `SV_MUSIC_DIR` | `/music` | music folder of all bands (read-only); the subfolder of each band is chosen in the app. Without Docker there is no default |
| `SV_NEXTCLOUD_URL` | – | Nextcloud to [sync the MP3s](#syncing-the-mp3s-with-a-nextcloud) with, e.g. `https://cloud.example.com` |
| `SV_NEXTCLOUD_USER` / `SV_NEXTCLOUD_PASSWORD` | – | its user name (not the e-mail address) and an app password |
| `SV_GOOGLE_CLIENT_ID` / `SV_GOOGLE_CLIENT_SECRET` | – | Google app for the [Google calendar of the band](#google-calendar-of-the-band) |
| `SV_DISTANCES` | – | `off` = do not look up the distances for the [mileage log](#mileage-log-logbook) at OpenStreetMap; everybody then enters the kilometers by hand |
| `SV_OPERATOR_NAME` / `SV_OPERATOR_CONTACT` | – | who runs the server; both together turn on the public pages `/about` and `/privacy`, see [Privacy policy](#privacy-policy) |
| `SV_BANDS_DIR` | `/data/bands` | the bands, one folder each, see [Several bands](#several-bands). The folder above it is the data folder |
| `SV_AUTH_USER` / `SV_AUTH_PASSWORD` | `band` / empty | administrator, created on the first start; a password changed here resets the account. Empty = no login, everyone may do everything, but only on the computer itself (`http://localhost:8080`), not from the network |
| `SV_VIEWER_USER` / `SV_VIEWER_PASSWORD` | `buehne` / empty | optional view-only account for the first band, e.g. for stage devices; also created on the first start |
| `SV_USERS_DB` | `users.sqlite` in the data folder | database with users, rights and logins |
| `SV_UID` / `SV_GID` | `0` / `0` | only for `docker-compose.yml`: user and group the container runs as, see [Synology, step 10](synology.md#10-optional-running-without-root) |
| `SV_REQUIRE_AUTH` | – | `1` = do not start without `SV_AUTH_PASSWORD` (set in `docker-compose.yml`) |

Older versions had a variable for the MP3 folder of each band (`SV_MEDIA_DIR`, `SV_MEDIA_DIR_<ID>`, `SV_HOST_MEDIA`). If its folder lies in the
music folder, the app takes it over at the first start and says so in the log; then the variable can be removed. Set `SV_HOST_MUSIC` (without Docker `SV_MUSIC_DIR`)
to a folder that contains the MP3 folders of all bands. `SV_DB`, `SV_DATA_DIR`, `SV_LYRICS_DIR` and `SV_SETTINGS` are no longer used.

The defaults are those of the Docker image; without Docker the paths start with `data/` in the current folder.

## Development

```sh
go test ./...                     # server
node --test jstest/*.mjs          # logic of the web app, translations
SV_MUSIC_DIR=/path/to/music go run . -demo
```

### Updating the Go version

Security updates for Go are released about once a month ([release history](https://go.dev/doc/devel/release)); every major version
is supported for about a year. The version is written in two places that must always match:

1. `go.mod`: `go get go@1.27.5 && go mod tidy`
2. `Dockerfile`: `FROM golang:1.27.5-alpine`

Both name the exact version on purpose. On a PC, `go run .` downloads it if necessary (from Go 1.21 on).
A Docker host pulls the matching base image instead of using an older one from its cache. If the
versions differ, the Docker build fails or builds with another version than the PC.
