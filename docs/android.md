# Android app

A small player for setlists, on the phone and in Android Auto. It signs in to your Setlist-Manager with the same user as in the browser and
plays the same setlists. The source is in `android/`.

- **On the phone:** setlists, songs, the recordings of a song, passages to repeat (the same ones as under “Practice” in the browser) and lyrics.
- **In Android Auto:** setlists and songs, and up to three buttons in the player:
  - next recording of the song, at the same position (only if there are several),
  - passage: first tap = start here, second = end here and repeat, third = stop repeating,
  - saved passages, one after the other (only if the song has some).

  The second line shows the recording and the passage. Android Auto does not let media apps show lyrics.
- Setlists are sorted by gig date, the next gig first.
- Your own exercises (**My account → My exercises** in the browser) are a playlist above the setlists, in Android Auto beside the bands. Needs a version of the app newer than v1.3.1.
- **Save offline** (in a setlist) loads all its recordings and lyrics. Everything else that was open once can also be opened without a
  connection. Saving a passage needs one.

The server needs the version with passages (`/api/practice/marks`); with an older one the app plays, but cannot save passages.

## Install

1. On the phone, open the Setlist-Manager in the browser, **My account → Android app → Download**, or take the APK from the [releases on GitHub](https://github.com/SeeAge/setlist-manager/releases). Open the file and allow the installation.
2. Open the app, enter the address of the server, user and password.
3. For Android Auto: Android Auto settings, tap “Version” ten times, then ⋮ > Developer settings > “Unknown sources”. Android Auto otherwise only shows apps from the Play Store.
   After that the app may have to be switched on under “Customize launcher”.

The server only offers the app after an administrator has uploaded the APK on the same page (**Upload APK**), or put it at
`data/android/setlist-manager.apk`. The server cannot build it, because the signing key is not in the repository.

## Update

An administrator uploads the new version the same way. From then on the app shows it above the setlists whenever it is opened:
**Update** loads the file from the server and opens the installer of Android. The app keeps its data; music stops while Android replaces it.

- The first time Android asks whether the Setlist-Manager may install apps. Allow it and go back.
- The app only offers a version with a higher number than its own. Android refuses a file that is signed with another key.
- Versions up to v1.3.1 cannot do this yet: install the next one once by hand, as above. The server has to be newer than v1.3.1, too.

## Build

JDK 17 or newer and the Android SDK (`ANDROID_HOME`, or `sdk.dir` in `android/local.properties`):

```sh
cd android
./gradlew :app:testDebugUnitTest   # tests, with a simulated Android
./gradlew :app:assembleDebug       # app/build/outputs/apk/debug
```

Android only installs an update if it is signed with the same key. For an APK to hand out create a key once and keep it:

```sh
keytool -genkeypair -keystore setlist-manager.jks -alias setlist-manager -keyalg RSA -keysize 4096 -validity 20000
SV_ANDROID_KEYSTORE=$PWD/setlist-manager.jks SV_ANDROID_KEYSTORE_PASSWORD=... ./gradlew :app:assembleRelease
```

`SV_ANDROID_VERSION=v1.2.3` sets the version. Android refuses an APK with a lower version than the installed one.

## Release

Publishing a release on GitHub with a tag such as `v1.2.3` starts the workflow `.github/workflows/android.yml`. It builds and signs the app with
this version and attaches it as `setlist-manager-v1.2.3.apk`. It needs two secrets of the repository (Settings → Secrets and variables → Actions):

- `ANDROID_KEYSTORE_BASE64`: the file with the key as Base64. On Windows, PowerShell puts it on the clipboard:
  `[Convert]::ToBase64String([IO.File]::ReadAllBytes("C:\path\setlist-manager.jks")) | Set-Clipboard`
- `ANDROID_KEYSTORE_PASSWORD`: its password

To check them without a release, start the workflow by hand (Actions → Android app for the release → Run workflow). It then attaches nothing.
Keep a copy of the key and the password somewhere safe: nobody can read them back from GitHub, and without them there are no more updates.
