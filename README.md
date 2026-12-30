# Setlist-Manager

<p align="center"><img src="docs/images/logo.png" alt="Setlist-Manager logo: a jack cable in the shape of an S" width="480"></p>

[![Tests](https://github.com/SeeAge/setlist-manager/actions/workflows/test.yml/badge.svg)](https://github.com/SeeAge/setlist-manager/actions/workflows/test.yml)

**Repertoire, setlists and stage view for cover bands, in one self-hosted web app.**

Setlist-Manager accompanies a band from choosing the songs to the last note: maintain songs and singers,
put setlists together, practice at home and in the car, and show lyrics, sheet music and tempo at the gig. It runs in the browser on
PCs, tablets and phones, and there is an Android app for practicing. The live views also work **without internet**.

![Overview with all tools and the upcoming gigs](docs/images/overview.png)

## Features

### Planning setlists

The gigs of the year are kept in one table with times, venue, line-up and technology. A setlist takes all of that from its gig.

![Table of the gigs of a year with status, times, line-up and setlist](docs/images/gigs.png)

The gigs can be written into the **Google calendar** of the band, which invites everybody who takes part; absences entered there show up when planning a gig.

![Calendar of a month with gigs, rehearsals and absences](docs/images/calendar.png)

What the band was paid is split under **Fees**: the band and the substitutes first, the rest equally among those who played, with a total per person and year
for the tax return. Only administrators and users with the right to it see that.

![Fees of a year with the share of every member and the pay of the substitutes](docs/images/fees.png)

A **mileage log** adds up everybody's own trips to rehearsals and gigs for the tax return.

Type songs (with autocompletion) or drag them in. The editor keeps track of length, breaks and
clock times, picks the singers depending on who is present, and points out duplicate songs, missing singers,
guitar changes and songs a substitute cannot play.

![Setlist editor with sets, singers, length and song list](docs/images/setlists.png)

### On stage

Black background, large text, controlled by foot switch, keyboard or swiping. With “Save offline” everything
is on the device. Everyone gets the view they need:

| Vocals: setlist | Vocals: lyrics, colored by voice |
|---|---|
| ![Setlist on stage with remaining time and expected end](docs/images/vocals-setlist.png) | ![Lyrics with colors for lead voice, second voice, duet and audience](docs/images/vocals.png) |
| **Keyboard: sheet music with transposition** | **Metronome: tempo for each song** |
| ![Sheet with chords and the note Transpose −2](docs/images/keyboard.png) | ![Metronome with a light and 112 BPM](docs/images/metronome.png) |

### Practicing at home and in the car

Listen to the MP3s of a setlist in the right order, switch between the recordings of a song and repeat a difficult passage, also offline
and with the phone locked. In the browser, or with the **Android app**, which also works in **Android Auto**.

| In the browser | Android app |
|---|---|
| <img src="docs/images/practice.png" alt="Practice player in the browser with recordings and a repeated passage" width="360"> | <img src="docs/images/android-app.png" alt="Android app with recordings, a repeated passage and lyrics" width="360"> |

- From the first release after v1.1.0 on, the app is attached to the [releases](https://github.com/SeeAge/setlist-manager/releases) as an APK. How to install it: [docs/android.md](docs/android.md)
- Player apps for Subsonic servers, such as Tempus, show the setlists as playlists: [manual](docs/manual.md#player-apps-and-android-auto)

### Maintaining the repertoire

All songs in one table with filters and direct editing: versions, singers, keys, guitar tuning, tempo
and which substitutes can play them.

![Repertoire as a table with singers, keys and tunings](docs/images/repertoire.png)

Every song can have several recordings: original, transposed, rehearsal, karaoke and second voice. Upload the MP3s in the app, keep them
in sync with a folder of your **Nextcloud**, in both directions, or use an existing folder. The server can transpose the original to the key of your singer
and set the ID3 tags from the file names.

![Audio page with the recordings of each song by kind](docs/images/audio.png)

### Editing lyrics and sheet music

Its own editor with colors for voices or people, a chord font and import from DOCX. Sheets can also contain
images.

![Lyrics editor with buttons for the voices](docs/images/lyrics-editor.png)

### Printing

Print versions for band, stage, mixer, lights and drums, plus a list of titles for GEMA (the German performing rights society), also as PDF.

<img src="docs/images/print.png" alt="Print version of a setlist" width="600">

### And also

- **Several bands:** each with its own database
- **Users and rights:** administrators, editors, view-only users, and substitutes who only see their own setlists
- **English and German**, switchable per device; more languages are easy to add (`ui/js/i18n.js`)
- **Dark and light** for the tools, switchable or following the system; the stage is always black

All features are described in detail in the **[manual](docs/manual.md)**.

## Try it

With [Go](https://go.dev/dl/) 1.27.5 or later (from Go 1.21 on, the right version is downloaded automatically):

```sh
git clone https://github.com/SeeAge/setlist-manager.git
cd setlist-manager
go run . -demo
```

Then open <http://localhost:8080>. `-demo` fills an empty database with a small sample repertoire. Without a
password there is no login, and the app is only available on your own computer. To open it from other devices, set `SV_AUTH_PASSWORD`.

## Install

With Docker, for example on a NAS or a small server. The image for Intel and ARM is ready-made:

```sh
docker run -d --name setlist-manager -p 8080:8080 \
  -e SV_REQUIRE_AUTH=1 -e SV_AUTH_USER=admin -e SV_AUTH_PASSWORD='a-long-password' \
  -v "$PWD/data:/data" ghcr.io/seeage/setlist-manager:dev
```

- `dev` is the latest version of `main` after all tests have passed. From the first release after v1.1.0 on, `latest` is the latest release.
  To build the image yourself: `docker build -t setlist-manager .`
- Browsers only allow saving offline over **HTTPS**. Outside your own computer, put a reverse proxy with a
  certificate in front of it.
- MP3s for practicing: upload them in the app, [sync them with a Nextcloud](docs/manual.md#syncing-the-mp3s-with-a-nextcloud), or mount an existing folder with `-v /path/to/music:/music:ro` and choose
  the subfolder of your band under “Bands”.
- All data is in the folder `data`. Back up this folder.
- For Synology NAS there are [step-by-step instructions](docs/synology.md). Paths, port and
  passwords for `docker-compose.yml` go into a `.env` file (template: `.env.example`).
- More settings: [configuration](docs/manual.md#configuration-environment-variables).

## Technology

- **Server:** Go with SQLite, a single program without further services
- **Web app:** HTML, CSS and JavaScript without a framework or build step, works offline as a PWA
- **Docker image:** based on Ubuntu, for amd64 and arm64; [Rubber Band](https://breakfastquay.com/rubberband/) and [LAME](https://lame.sourceforge.io/) transpose recordings
- **Android app:** Kotlin with Jetpack Compose and Media3, source in `android/`

```sh
go test ./...               # server
node --test jstest/*.mjs    # logic of the web app
```

Both also run on GitHub for every pull request, together with a build of the Docker image and, if something changed in `android/`, the tests of the Android app.

The screenshots show the dark theme. Print versions stay white like the paper. People and gigs are sample data, the lyrics shown are made up.

## License

Copyright © 2026 SeeAge. Setlist-Manager is free software under the [GNU Affero General Public License 3.0](LICENSE)
(version 3 only, `AGPL-3.0-only`). You may use, change and share it. If you distribute a changed version or let others
use it over a network, you must offer them its source code under the same license; point `SOURCE_URL` in
`ui/js/app.js` to your own repository for this. There is no warranty.

Improvements are welcome, preferably as a pull request.
