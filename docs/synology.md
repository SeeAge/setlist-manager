# Installing Setlist-Manager on a Synology NAS

Instructions for DSM 7.2 with **Container Manager**. The container is built from the source code on the
Synology (so it fits Intel and ARM models); a ready-made image is available too, see step 8. Menu names are those of the English DSM.

Folders on the Synology:

| Folder | Contents |
|---|---|
| `/docker/setlist-manager/app` | source code from GitHub (incl. `docker-compose.yml`) |
| `/docker/setlist-manager/data` | all data, **back this up** |
| `/docker/setlist-manager/data/bands/<id>` | one folder per band with its own `setlist.sqlite`; the first band of a new installation is in `first-band` |
| `/docker/setlist-manager/data/users.sqlite` | users and rights, created by the server |
| `/docker/setlist-manager/data/exercises` | audio files that users uploaded under “My exercises” |
| e.g. `/docker/nextcloud/data/<user>/files/Music` | MP3s of all bands, mounted read-only (`SV_HOST_MUSIC` in `.env`) |

## 1. Preparation

1. **Package Center** → install *Container Manager* (if not there yet).
2. **File Station** → in the shared folder `docker`, create the folders
   `setlist-manager/app` and `setlist-manager/data`.

## 2. Getting the code onto the Synology

1. On GitHub <https://github.com/SeeAge/setlist-manager> → **Code** → **Download ZIP**.
2. Unpack the ZIP and upload the **contents** of the folder `setlist-manager-main`
   (`Dockerfile`, `docker-compose.yml`, `main.go`, `internal`, `ui`, …) with File Station to
   `/docker/setlist-manager/app`.

Alternatively by SSH: `git clone https://github.com/SeeAge/setlist-manager.git /volume1/docker/setlist-manager/app`.
This also makes updates easier, see step 8.

## 3. Transferring an existing database

Skip this step for a new installation: the server creates an empty database.

1. Stop Setlist-Manager on the PC. Only then is the database complete in one file.
2. Upload `data\bands\first-band\setlist.sqlite` from the folder on the PC to
   `/docker/setlist-manager/data/bands/first-band/` (`first-band` is the folder of the first band).
   If there is a non-empty `setlist.sqlite-wal` next to it, the server had not been stopped yet.

From now on the database on the Synology is the one that counts. Changes made on the PC
are not transferred automatically.

### More bands

Only copy the folders of the new bands from the PC, **not `bands/first-band`**: otherwise the version from the PC overwrites
the database that counts on the Synology.

A new, empty band is created in the app (**Overview → Bands**). To take over an existing database, create
one folder per band under `/docker/setlist-manager/data/bands/` and put its `setlist.sqlite` there,
e.g. `bands/acoustic-duo/setlist.sqlite` and `bands/second-band/setlist.sqlite`. Then restart the container,
and the choice of bands appears on the overview. The MP3 folder of every band
is chosen there too, with the button **MP3 folder**; `.env` stays as it is.

## 4. Setting the password and creating the project

1. First, in `/docker/setlist-manager/app`, copy the file `.env.example` to **`.env`**
   (File Station: copy, rename) and fill it in with the Text Editor package:
   - `SV_AUTH_PASSWORD` → a **long password** (at least 16 characters, e.g. four
     random words). With it the server creates the administrator on the first start. You can choose any username.
   - Optional `SV_VIEWER_PASSWORD`: a view-only account for stage devices. All other users are created later in the app.
   - `SV_PORT`, if not 8080.
   - `SV_HOST_MUSIC` → the music folder with the MP3s of all bands, e.g. in a Nextcloud on the same Synology. After the first
     sign-in, choose the subfolder of your band under **Overview → Bands → MP3 folder**. Without a custom
     `NEXTCLOUD_DATADIR`, the data of Nextcloud AIO is under
     `/volume1/@docker/volumes/nextcloud_aio_nextcloud_data/_data/<user>/files/…`. Without this entry only MP3s uploaded in the app are there.
2. **Container Manager** → **Project** → **Create**.
3. Project name `setlist-manager`, path `/docker/setlist-manager/app`,
   source: use the existing `docker-compose.yml`.
4. **Next** → (skip the web portal settings) → **Done**. Container Manager now builds
   the image (3–5 minutes) and starts the container.
5. Under **Container** → `setlist-manager` → **Log** there should be
   `Setlist-Manager listening … auth=true` and, with MP3s, `MP3s linked …`.

## 5. Testing in the home network

Open `http://<IP of the Synology>:8080` in the browser and sign in with the username and password from `.env`.
Repertoire, setlists, lyrics and the player should work.

Over `http://`, **saving offline and keeping the screen on do not work**: browsers only allow
this over HTTPS. That is what step 6 is for.

## 6. Making it reachable from outside over HTTPS

1. **Address:** Control Panel → External Access → **DDNS** → e.g. `myband.synology.me`
   (or your own domain). Use a separate subdomain for the app,
   e.g. `setlist.myband.synology.me` or `setlist.example.com`.
2. **Certificate:** Control Panel → Security → **Certificate** → Add →
   *Let's Encrypt* for this subdomain.
3. **Reverse proxy:** Control Panel → Login Portal → Advanced → **Reverse Proxy** → Create:
   - Source: protocol **HTTPS**, hostname `setlist.…`, port **443**, **enable HSTS**
   - Destination: protocol **HTTP**, hostname `localhost`, port **8080** (or your `SV_PORT`)
   - Tab *Custom Header* → Create:
     `X-Real-IP` = `$remote_addr` and `X-Forwarded-For` = `$proxy_add_x_forwarded_for`
     (so that the block after wrong passwords hits the right sender).
4. Certificate → **Settings** → choose the new certificate for the entry `setlist.…`.
5. **Router:** forward only port **443** (TCP) to the Synology. **Do not open port 8080.**
   If another service such as Nextcloud already uses the Synology reverse proxy on 443, this forwarding
   already exists; then only create the new reverse proxy entry.

Test: open `https://setlist.…` on a phone in the mobile network, sign in, use “Save offline” on a setlist,
switch on airplane mode, open the setlist.

## 7. Access protection: what it can and cannot do

Everyone signs in with their own username and password. Administrators create the users in the app
(**Overview → Users**): everyone, administrators too, sees the bands assigned to them there, optionally with the right
to edit setlists or repertoire, lyrics and sheet music, or as a substitute who only sees their own setlists and the recordings. Over HTTPS, passwords and data are transferred encrypted.

**Moving from the former shared login:** nothing to do. On the first start the server creates the accounts from
`.env`: `SV_AUTH_USER` as administrator, `SV_VIEWER_USER` (if it has a password) view-only for the first band.
Every device signs in once more; setlists saved offline are kept.

**Forgot the admin password:** enter a new `SV_AUTH_PASSWORD` in `.env` and run `update.sh -f`. This resets
the account and signs it out everywhere. If `.env` stays unchanged, the password changed in the app still applies.

Built in:
- The container does not start without a password (`SV_REQUIRE_AUTH=1`).
- Passwords and logins are only stored as hashes in `data/users.sqlite`.
- Exception: the password a user creates for a player app (**My account**) is stored readable, because the protocol of these apps
  requires it. It is random and only opens setlist names and recordings. The apps send a code derived from it in the address, so the log of the reverse proxy may contain it.
- A device stays signed in for 180 days after its last connection. Blocking, deleting or a new password ends
  the logins of the user at once; changed rights apply at once.
- After 10 wrong passwords within 15 minutes the sender's IP is blocked for new logins for up to 15 minutes;
  failed attempts are in the container log (`login failed`). Devices already signed in are not affected.
- Writing requests from other websites are rejected (protection against CSRF).
- The MP3 folder is mounted read-only, the app cannot change anything in the Nextcloud.
- The page cannot be embedded in other pages; strict Content Security Policy.

Limits:
- No two-factor authentication.
- Setlists, lyrics and MP3s saved offline are in the browser of the devices and can be opened without a login
  (on purpose, for the stage). A lost, unlocked tablet gives this data away. It can be deleted when signing out.

Also recommended:
- Control Panel → Security → enable the **Firewall**: allow port 443 only from your own country
  (and the countries you play in), 8080 only from the home network.
- If you do not want the app on the public internet at all: **Tailscale** (Package Center) on
  the Synology and the devices; then nothing is open in the router.

## 8. Installing updates

The most convenient way is to let the Synology fetch new versions itself with `git pull`. The script
`synology/update.sh` only rebuilds if there is something new on GitHub and does not touch the
database or the `.env` with passwords, paths and port.

### One-time setup

1. **Package Center** → install *Git Server* (it brings the command `git`).
2. Control Panel → Terminal & SNMP → **enable SSH**, then on the PC
   `ssh <your DSM user>@<NAS IP>` and `sudo -i`.
3. If you installed from the ZIP, replace the code folder with a Git clone (the old one stays as `app-old`):

   ```sh
   cd /volume1/docker/setlist-manager
   mv app app-old
   git clone https://github.com/SeeAge/setlist-manager.git app
   cp app-old/.env app/.env   # keep the .env you filled in
   chmod 600 app/.env
   ```

4. Test: `sh /volume1/docker/setlist-manager/app/synology/update.sh -f`
   rebuilds and starts the container. In Container Manager it still appears under the
   project `setlist-manager`.
5. **Control Panel → Task Scheduler** → Create → Scheduled Task →
   *User-defined script*:
   - General: name “Update Setlist-Manager”, user **root**,
     **untick Enabled** (then it only runs when you start it)
   - Task Settings → command:
     `sh /volume1/docker/setlist-manager/app/synology/update.sh`

   If you prefer automatic updates: tick “Enabled” and choose e.g.
   daily at 04:00 in the schedule.

### Afterwards

- To update: Task Scheduler → select the task → **Run**.
  What happened is shown under Action → View Result.
  Or by SSH: `sudo sh /volume1/docker/setlist-manager/app/synology/update.sh`
- The devices show “Reload” the next time they are opened with internet.
- To change the port or reset the admin password: edit `.env` and run `update.sh -f`.

### Ready-made image instead of building

GitHub publishes an image for Intel and ARM. With it the Synology only downloads instead of building.
The Git clone stays, because `docker-compose.yml` and `update.sh` come from it.

1. Add one line to `.env`:

   ```sh
   SV_IMAGE=ghcr.io/seeage/setlist-manager:dev
   ```

   | Tag | Contents |
   |---|---|
   | `dev` | latest version of `main`, after all tests have passed |
   | `latest`, `v2`, `v2.0`, `v2.0.0` | releases, from the first release after v1.1.0 on |

2. Run `update.sh` as usual. It downloads the image and replaces the container; the data and all other settings stay.

After a merge it takes some minutes until GitHub has published the new image; `update.sh` tells you if it is still missing.
In Container Manager do not use **Action → Build** then, as that builds from the source code again.
To go back to building, remove the line and run `update.sh -f`.

### Without Git

Download a new ZIP from GitHub, replace the contents of `/docker/setlist-manager/app` (keep your own
`.env`) and in Container Manager → Project `setlist-manager` → **Action → Build**.

## 9. Backup

Back up `/docker/setlist-manager/data` with **Hyper Backup**; the MP3s in the app are in there too. For a copy that is guaranteed to be consistent,
stop the container briefly (or back up at night when nobody is editing).

## 10. Optional: running without root

The program in the container runs as root by default. It does not need that; another user limits the damage if there
is ever a security hole in it. That user must be able to write to the data folder and to read the MP3 folders.

1. By SSH as root (`sudo -i`), find the numbers of your DSM user: `id <your DSM user>` shows e.g. `uid=1026(…) gid=100(users)`.
2. Check that this user can read the MP3s, with the path from `SV_HOST_MUSIC`: `ls -ln <path>`.
   The files need an `r` for others (`-rw-r--r--`) and the folders `r` and `x` (`drwxr-xr-x`). If only their group may read them, use the
   number of that group (4th column) as `SV_GID`. Do not change the permissions inside the Nextcloud.
3. Back up the data folder (step 9), then stop the container and give the data to the user:

   ```sh
   docker stop setlist-manager
   chown -R 1026:100 /volume1/docker/setlist-manager/data
   ```

4. Enter `SV_UID=1026` and `SV_GID=100` in `.env` and run `update.sh -f`.
5. Test: change and save something, play an MP3, and look at the container log for `permission denied`.

To go back, remove the two lines from `.env` and run `update.sh -f`; root can also use the changed files.
