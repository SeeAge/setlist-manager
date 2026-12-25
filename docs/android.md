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
- **Save offline** (in a setlist) loads all its recordings and lyrics. Everything else that was open once can also be opened without a
  connection. Saving a passage needs one.

The server needs the version with passages (`/api/practice/marks`); with an older one the app plays, but cannot save passages.

## Install

1. On the phone, open the Setlist-Manager in the browser, **My account → Android app → Download**. Open the file and allow the installation.
2. Open the app, enter the address of the server, user and password.
3. For Android Auto: Android Auto settings, tap “Version” ten times, then ⋮ > Developer settings > “Unknown sources”. Android Auto otherwise only shows apps from the Play Store.
   After that the app may have to be switched on under “Customize launcher”.

The server only offers the app after an administrator has uploaded the APK on the same page (**Upload APK**), or put it at
`data/android/setlist-manager.apk`. The server cannot build it, because the signing key is not in the repository. New versions are uploaded
the same way; the phone installs them over the old one and keeps its data.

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

Raise `versionCode` in `android/app/build.gradle.kts` for every version you hand out.
