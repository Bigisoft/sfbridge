#!/bin/sh
# sfbridge installer. Run as root on the phone (devel-su).
# Argument: a private directory (owned by you or root, not writable by group
# or others) holding sfbridge, sfbridge.apk, sfbridge.service,
# MediaWidget.qml and mediawidget.json, as unpacked from the release archive.
# The files are copied into a root-only directory, checked, and installed
# from that copy. App Support (Android) must be running.
set -e
S=${1:-$PWD/sfbridge}
owner_ok() { o=$(stat -c %U "$1"); [ "$o" = root ] || [ "$(stat -c %u "$1")" -ge 100000 ]; }
no_gw() { [ $(( 0$(stat -c %a "$1") & 022 )) -eq 0 ]; }
if [ -L "$S" ] || [ ! -d "$S" ] || ! owner_ok "$S" || ! no_gw "$S"; then
  echo "refusing $S: not a private directory (chmod 700 it)"; exit 1
fi
P=$(mktemp -d /root/sfbridge.XXXXXX)
trap 'rm -rf "$P"' EXIT
for f in sfbridge sfbridge.apk sfbridge.service MediaWidget.qml mediawidget.json; do
  cp -P "$S/$f" "$P/$f"
  if [ -L "$P/$f" ] || [ ! -f "$P/$f" ]; then echo "refusing $S/$f"; exit 1; fi
done
A=/usr/sbin/appsupport-attach

echo "== 1. Android app"
apkd-install "$P/sfbridge.apk" 2>&1 | tail -n 3 || true
sleep 3
$A pm list packages org.sfbridge | grep -q org.sfbridge || { echo "the Android app did not install: is App Support running?"; exit 1; }
$A pm grant org.sfbridge android.permission.POST_NOTIFICATIONS && echo "notification permission granted"
# App Support refuses broadcasts to apps that are not on the battery whitelist
$A cmd deviceidle whitelist +org.sfbridge >/dev/null && echo "added to the battery whitelist"

echo "== 2. Sailfish service"
install -m 755 "$P/sfbridge" /usr/local/bin/sfbridge
install -m 644 "$P/sfbridge.service" /etc/systemd/system/sfbridge.service
systemctl daemon-reload
systemctl enable sfbridge >/dev/null 2>&1
systemctl restart sfbridge
sleep 2
echo "sfbridge: $(systemctl is-active sfbridge)"

echo "== 3. Media card in the Events view"
install -d -m 755 /usr/share/sfbridge /usr/share/lipstick/eventswidgets
install -m 644 "$P/MediaWidget.qml" /usr/share/sfbridge/MediaWidget.qml
install -m 644 "$P/mediawidget.json" /usr/share/lipstick/eventswidgets/mediawidget.json
echo "the media card appears after the next restart of the home screen or the phone"

rm -rf "$S"
echo "installed"