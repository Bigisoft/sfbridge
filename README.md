# sfbridge - Sailfish notifications on your watch, and a media card

**Made for Jolla phones running Sailfish OS.** Tested on the Jolla Phone (2026) with Sailfish OS 5.2 and Android App Support (Android 15).

## What it does for you

Sailfish OS can run Android apps, but the two worlds do not share notifications in both directions. If your smartwatch's companion app is an Android app (for example Garmin Connect), it never sees your Sailfish notifications: no SMS, call or email alerts on your wrist.

sfbridge fixes that. Every Sailfish notification is copied into Android, where your watch app picks it up and sends it to the watch, just like on an Android phone.

It also adds:

- **Ringing calls on the watch**: while a call rings, the watch shows "Incoming call" with the caller's name from your Sailfish contacts. It disappears as soon as you answer, reject or miss the call (a missed call then arrives as a normal notification).
- A **media card** in the Events view (swipe up from the bottom), with the song, artist and play/pause/skip buttons for whatever is playing, Sailfish or Android.
- **The screen stays awake during videos** in Android apps (Instagram reels, YouTube and so on), the way Android does. When you leave the app, the screen turns off normally again.
- Notifications that came from Android in the first place are not copied back, so nothing shows up twice.

## Install

You need a Jolla phone with Sailfish OS 5.x and Android App Support.

1. On your Jolla phone, allow apps from outside the Jolla Store: **Settings > Security > Untrusted software** and turn it on.
2. Download the latest **sfbridge-...aarch64.rpm** from the [Releases page](https://github.com/Bigisoft/sfbridge/releases/latest) on the phone.
3. Tap the downloaded file (in the browser's downloads or the File Manager) and confirm **Install**.

sfbridge has no icon in the app grid: it works in the background. Within a minute of App Support running, it installs its small Android helper app, **Sailfish**, by itself. Then:

1. In your watch app (for example Garmin Connect), open its notification settings and allow the app called **Sailfish**. If it is not listed, close the watch app completely and open it again.
2. Restart the phone once so the media card appears in the Events view.

**Updating:** download the newer RPM from the Releases page and tap it. The Android helper app is updated too, and your settings are kept. If you installed an older version with `install.sh`, the RPM replaces it.

## How it works (technical)

```
Sailfish app --Notify--> session bus --(monitored by sfbridge, root)
oFono call ringing --> system bus ----/   |
                  appsupport-attach am broadcast -n org.sfbridge/.Rx
                                          |
                 Android app org.sfbridge posts an Android notification
                                          |
                  watch app (NotificationListener) -> watch
```

- **`forwarder/`** is the `sfbridge` service (Go, static linux/arm64). It runs as root because only root may monitor the user's session bus (`BecomeMonitor`) and use `appsupport-attach`. It watches `org.freedesktop.Notifications.Notify` calls, their replies from the notification server only (to learn the notification ids) and its `NotificationClosed` signals, and forwards new and closed notifications as explicit broadcasts to the Android receiver.
  - Notifications that App Support itself created from Android are skipped (sender check), so there is no loop.
  - An optional skip list, `/etc/sfbridge/skip`, holds app names that are never copied, one per line.
  - The service only orders itself after `appsupport@defaultuser` and never starts App Support; while App Support is stopped, broadcasts are dropped (logged once). Broadcasts wait in a queue of 64; when it is full the oldest one is dropped.
  - **Ringing calls** (`calls.go`): Sailfish shows an incoming call as a full-screen window, not a notification, so the service also watches oFono on the system bus (`VoiceCallManager.CallAdded`/`CallRemoved`, `VoiceCall.PropertyChanged`). A call in state `incoming` or `waiting` is posted with `kind=call`, named from the Sailfish contacts database (read-only lookup by the last 8 digits, 2 s limit, run as the session user with the `privileged` group like contactsd, not as root), and cancelled when the state changes or the call is removed. The Android app posts it ongoing, on its own silent high-importance channel ("Incoming calls").
  - **Keep awake**: every 8 s while the display is on and the top window belongs to App Support (`org.nemomobile.compositor.privateTopmostWindowProcessId`, checked against the appsupport cgroup), it reads Android's wake locks (`dumpsys power`). While a `SCREEN_BRIGHT`, `SCREEN_DIM` or `FULL` wake lock is held it requests `com.nokia.mce.request.req_display_blanking_pause` (refreshed, since mce's pause lasts 60 s) and cancels it otherwise. Android apps in the background never keep the screen on.
  - **Android setup** (`android.go`): the APK ships as a plain file, `/usr/share/sfbridge/sfbridge.apk`, with its versionCode in `/usr/share/sfbridge/apk-version`. Every 30 s the service asks systemd whether `appsupport@defaultuser` runs; once Android has booted (`sys.boot_completed`), and every 5 minutes after that, it checks `dumpsys package org.sfbridge` and installs the APK with `apkd-install` when the app is missing or older, grants `POST_NOTIFICATIONS` when it is not granted, and adds `org.sfbridge` to the deviceidle whitelist when it is not on it. So the app is set up even when App Support was not running at install time, and again after an OS update resets App Support. Errors are logged once (`journalctl -u sfbridge`); an install that does not take is retried after App Support restarts.
  - `nowplaying.go` can also post a "Now playing" notification (off by default since the media card replaced it; set `SFBRIDGE_NOWPLAYING=1` in the unit to enable).
- **`android/`** is the tiny Android app `org.sfbridge` (only an info screen, which watch apps need in order to list it). Its receiver posts each Sailfish notification as an Android notification with category `transport`: App Support's own bridge ignores that category, which stops the copy from coming back to Sailfish.
- **`widget/`** is the Events view media card: a lipstick events widget (`/usr/share/lipstick/eventswidgets/mediawidget.json`, pointing at `/usr/share/sfbridge/MediaWidget.qml`) using `Sailfish.Media` MPRIS controls. Lipstick reads the widget list at start, so a new card appears after the home screen restarts. It hides itself when nothing is playing.

### Requirements

- Sailfish OS 5.x on aarch64 with Android App Support (`/usr/sbin/appsupport-attach`, `apkd-install`).

### Packaging and building from source

sfbridge is an RPM (`rpm/sfbridge.spec`) built by GitHub Actions (`.github/workflows/rpm.yml`): a pushed version tag cross-compiles the service (`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`), builds and signs the Android app with the Android SDK (build-tools 35.0.0, platform 35, JDK 17; the same steps as `android/build.ps1`, whose `--version-code`/`--version-name` are the app's version), runs `rpmbuild --target aarch64` on Ubuntu and attaches the RPM to the release.

The package installs:

- `/usr/bin/sfbridge` and `/usr/lib/systemd/system/sfbridge.service` (enabled in `%post`, so it can be switched off like any service);
- `/usr/share/sfbridge/sfbridge.apk` and `apk-version` (the service installs the app into App Support);
- `/usr/share/sfbridge/MediaWidget.qml` and `/usr/share/lipstick/eventswidgets/mediawidget.json`.

Installing it over an older `install.sh` install removes the old service copies and keeps `/etc/sfbridge/skip` and the installed Android app. Removing the package stops the service and uninstalls the Android app.

**Signing.** Android only accepts updates signed with the same key as the installed app. The key is `android/sfbridge.keystore` (alias `sfbridge`, never committed; `android/build.ps1` creates it on the first local build). CI reads it from two repository secrets: `SFBRIDGE_KEYSTORE_B64` (the keystore file, base64) and `SFBRIDGE_KEYSTORE_PASS` (its password, also the key password). An app signed with a different key must be uninstalled first. Bump `--version-code` in `build.ps1` whenever the Android app changes.

To build locally on Linux, install `rpm`, Go, JDK 17 and the Android SDK, then follow the steps in the workflow file. On Windows, `android\build.ps1` builds the APK (set `ANDROID_SDK_ROOT` and `JAVA_HOME`).

### Good to know

- Garmin Connect only lists and forwards apps that have a launcher activity, and it caches its list of installed apps. After the first install, restart it once.
- App Support blocks broadcasts to Android apps that are not on the battery (deviceidle) whitelist; the service adds `org.sfbridge`.
- App Support's bridge skips Android notifications with MediaStyle, DecoratedMediaCustomViewStyle or category `transport`, and non-call group summaries.
- Do not `am force-stop com.android.settings` inside App Support: a stopped Settings app no longer receives Bluetooth pairing requests.

## Update notices

Once a day the phone asks GitHub whether a newer version of this add-on is out. If there is one, you get a notification; tap it to open the download page, then install the new RPM as before. Nothing is downloaded or installed on its own, and the notice goes away once the update is installed. Turn it off in a terminal on the phone with `dconf write /apps/sfupdate/enabled false` (this turns it off for all add-ons from the same author; `dconf reset /apps/sfupdate/enabled` turns it back on).

Technical: the user timer `sfbridge-update.timer` (enabled for all users with `systemctl --global enable`, runs 10 minutes after the session starts and then hourly) runs `/usr/libexec/sfbridge/sfupdate-check`. Each add-on registers itself in `/usr/share/sfupdate/repos.d/sfbridge` and ships its own copy of the script; the first run of a day checks every registered add-on in one go (`https://api.github.com/repos/<repo>/releases/latest`, no account or token, so only public repositories), the others find it done (state and lock in `~/.cache/sfupdate`). A newer version is kept in dconf `/apps/sfupdate/available/<package>` for the apps and announced once per version with a notification whose tap action opens the release page in the browser. On every run, and right after an install, notices for versions now installed are withdrawn.

## Something went wrong?

Commands below go in the **Terminal** app (turn on **Settings > Developer tools** first); `devel-su` asks for the developer password you set there. Removing the add-on (see Uninstall) always puts the phone back the way it was.

- **Notifications or calls no longer reach the watch**: check that Android App Support is running (open any Android app once), then restart the bridge with `devel-su systemctl restart sfbridge`. Make sure the watch's phone app (Garmin Connect) is connected.
- **App Support starts even though you keep it off**: this add-on does not start it; another app or a restart does.

## Uninstall

In the Terminal: `devel-su pkcon remove sfbridge` (it has no app icon). This stops the service, uninstalls the Android helper app (if App Support is running; otherwise remove **Sailfish** from Android's app settings later) and removes the media card after the next restart of the home screen. Your skip list in `/etc/sfbridge` is kept.

## License

MIT, see [LICENSE](LICENSE). Not affiliated with Jolla or Garmin.
