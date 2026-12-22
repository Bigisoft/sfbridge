# sfbridge - Sailfish notifications on your watch, and a media card

**Made for Jolla phones running Sailfish OS.** Tested on the Jolla Phone (2026) with Sailfish OS 5.2 and Android App Support (Android 15).

## What it does for you

Sailfish OS can run Android apps, but the two worlds do not share notifications in both directions. If your smartwatch's companion app is an Android app (for example Garmin Connect), it never sees your Sailfish notifications: no SMS, call or email alerts on your wrist.

sfbridge fixes that. Every Sailfish notification is copied into Android, where your watch app picks it up and sends it to the watch, just like on an Android phone.

It also adds:

- A **media card** in the Events view (swipe up from the bottom), with the song, artist and play/pause/skip buttons for whatever is playing, Sailfish or Android.
- **The screen stays awake during videos** in Android apps (Instagram reels, YouTube and so on), the way Android does. When you leave the app, the screen turns off normally again.
- Notifications that came from Android in the first place are not copied back, so nothing shows up twice.

## Install

You need a Jolla phone with Sailfish OS 5.x and Android App Support running, and **Developer mode** turned on (Settings > Developer tools) with a root password set. Then, in the Terminal app:

```sh
cd ~/Downloads
curl -LO https://github.com/Bigisoft/sfbridge/releases/latest/download/sfbridge-aarch64.tar.gz
tar xzf sfbridge-aarch64.tar.gz && chmod 700 sfbridge
devel-su sh sfbridge/install.sh "$PWD/sfbridge"
```

`devel-su` asks for your root password. The installer sets up the Android helper app, the Sailfish service and the media card.

Then:

1. In your watch app (for example Garmin Connect), open its notification settings and allow the app called **Sailfish**. If it is not listed, close the watch app completely and open it again.
2. Restart the phone once so the media card appears in the Events view.

To remove it, see [Uninstall](#uninstall).

## How it works (technical)

```
Sailfish app --Notify--> session bus --(monitored by sfbridge, root)
                                          |
                  appsupport-attach am broadcast -n org.sfbridge/.Rx
                                          |
                 Android app org.sfbridge posts an Android notification
                                          |
                  watch app (NotificationListener) -> watch
```

- **`forwarder/`** is the `sfbridge` service (Go, static linux/arm64). It runs as root because only root may monitor the user's session bus (`BecomeMonitor`) and use `appsupport-attach`. It watches `org.freedesktop.Notifications.Notify` calls and their replies (to learn the notification ids) and `NotificationClosed` signals, and forwards new and closed notifications as explicit broadcasts to the Android receiver.
  - Notifications that App Support itself created from Android are skipped (sender check), so there is no loop.
  - An optional skip list, `/etc/sfbridge/skip`, holds app names that are never copied, one per line.
  - **Keep awake**: every 8 s while the display is on and the top window belongs to App Support (`org.nemomobile.compositor.privateTopmostWindowProcessId`, checked against the appsupport cgroup), it reads Android's wake locks (`dumpsys power`). While a `SCREEN_BRIGHT`, `SCREEN_DIM` or `FULL` wake lock is held it requests `com.nokia.mce.request.req_display_blanking_pause` (refreshed, since mce's pause lasts 60 s) and cancels it otherwise. Android apps in the background never keep the screen on.
  - `nowplaying.go` can also post a "Now playing" notification (off by default since the media card replaced it; set `SFBRIDGE_NOWPLAYING=1` in the unit to enable).
- **`android/`** is the tiny Android app `org.sfbridge` (only an info screen, which watch apps need in order to list it). Its receiver posts each Sailfish notification as an Android notification with category `transport`: App Support's own bridge ignores that category, which stops the copy from coming back to Sailfish.
- **`widget/`** is the Events view media card: a lipstick events widget (`/usr/share/lipstick/eventswidgets/mediawidget.json`) using `Sailfish.Media` MPRIS controls. It hides itself when nothing is playing.

### Requirements

- Sailfish OS 5.x on aarch64 with Android App Support (`/usr/sbin/appsupport-attach`, `apkd-install`).
- Root (Developer mode).

### Build from source

Needs Go 1.21+, the Android SDK (build-tools 35.0.0, platform 35) and JDK 17+.

```powershell
# Android app -> android\out\sfbridge.apk
$env:ANDROID_SDK_ROOT = 'C:\path\to\Android\Sdk'
$env:JAVA_HOME = 'C:\path\to\jdk-17'
.\android\build.ps1          # bump --version-code in build.ps1 for each update

# Service -> forwarder\sfbridge (linux/arm64, static)
cd forwarder
$env:CGO_ENABLED='0'; $env:GOOS='linux'; $env:GOARCH='arm64'
go build -trimpath -ldflags '-s -w' -o sfbridge .
```

The first Android build creates its own signing key, `android/sfbridge.keystore` (never committed). Android only accepts updates signed with the same key as the installed app, so keep it; an app built with a different key must be uninstalled first.

To install your own build, put `sfbridge`, `sfbridge.apk`, `forwarder/sfbridge.service` and the two files from `widget/` in one folder, `chmod 700` it, copy it to the phone and run `install.sh` on it as above.

### Good to know

- Garmin Connect only lists and forwards apps that have a launcher activity, and it caches its list of installed apps. After the first install, restart it once.
- App Support blocks broadcasts to Android apps that are not on the battery (deviceidle) whitelist; the installer adds `org.sfbridge`.
- App Support's bridge skips Android notifications with MediaStyle, DecoratedMediaCustomViewStyle or category `transport`, and non-call group summaries.
- Do not `am force-stop com.android.settings` inside App Support: a stopped Settings app no longer receives Bluetooth pairing requests.

## Uninstall

As root (`devel-su`):

```sh
systemctl disable --now sfbridge
rm /usr/local/bin/sfbridge /etc/systemd/system/sfbridge.service
systemctl daemon-reload
apkd-uninstall org.sfbridge
appsupport-attach cmd deviceidle whitelist -org.sfbridge
rm /usr/share/lipstick/eventswidgets/mediawidget.json
rm -r /usr/share/sfbridge
```

## License

MIT, see [LICENSE](LICENSE). Not affiliated with Jolla or Garmin.
