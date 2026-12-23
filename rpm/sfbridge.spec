# Packs a prebuilt static aarch64 binary and a signed APK: no stripping, no
# debuginfo, no automatic dependency scan (the binary is static Go).
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%define _binary_payload w6.xzdio
AutoReqProv: no

Name:       sfbridge
Version:    %{?ver}%{!?ver:0.0.0}
Release:    1
Summary:    Sailfish notifications on your watch through App Support, and a media card
License:    MIT
URL:        https://github.com/Bigisoft/sfbridge
Requires:   systemd
Requires:   python3-base
Requires:   glib2
Requires:   dconf

%description
sfbridge copies every Sailfish OS notification, and ringing calls, into
Android App Support, so an Android watch companion app (for example Garmin
Connect) sends them to the watch. It also adds a media card to the Events
view and keeps the screen awake while an Android app on screen plays video.
A root service does the work and installs its small Android helper app into
App Support by itself. Made for Jolla phones.

%install
rm -rf %{buildroot}
install -D -m 755 %{_sourcedir}/sfbridge %{buildroot}/usr/bin/sfbridge
install -D -m 644 %{_sourcedir}/sfbridge.service %{buildroot}/usr/lib/systemd/system/sfbridge.service
install -D -m 644 %{_sourcedir}/sfbridge.apk %{buildroot}/usr/share/sfbridge/sfbridge.apk
install -D -m 644 %{_sourcedir}/apk-version %{buildroot}/usr/share/sfbridge/apk-version
install -D -m 644 %{_sourcedir}/MediaWidget.qml %{buildroot}/usr/share/sfbridge/MediaWidget.qml
install -D -m 644 %{_sourcedir}/mediawidget.json %{buildroot}/usr/share/lipstick/eventswidgets/mediawidget.json
install -D -m 755 %{_sourcedir}/sfupdate-check %{buildroot}/usr/libexec/%{name}/sfupdate-check
install -D -m 644 %{_sourcedir}/%{name}-update.service %{buildroot}/usr/lib/systemd/user/%{name}-update.service
install -D -m 644 %{_sourcedir}/%{name}-update.timer %{buildroot}/usr/lib/systemd/user/%{name}-update.timer
install -D -m 644 %{_sourcedir}/%{name}.repo %{buildroot}/usr/share/sfupdate/repos.d/%{name}

%pre
# first package install over an older script install: stop it and remove
# the copies no package owns (the skip list in /etc/sfbridge and the
# installed Android app are kept; the widget files are replaced by this
# package's own copies)
if [ "$1" -eq 1 ] && [ -e /etc/systemd/system/sfbridge.service ]; then
    systemctl disable --now sfbridge >/dev/null 2>&1 || :
    rm -f /etc/systemd/system/sfbridge.service /usr/local/bin/sfbridge
    systemctl daemon-reload >/dev/null 2>&1 || :
fi

%post
# daily update check: enabled for every user, started in the running session
# (it also takes away an update notice right after the update is installed)
systemctl --global enable %{name}-update.timer >/dev/null 2>&1 || :
if loginctl list-sessions 2>/dev/null | grep -q seat0; then
    systemctl-user daemon-reload >/dev/null 2>&1 || :
    systemctl-user start %{name}-update.timer >/dev/null 2>&1 || :
    systemctl-user start --no-block %{name}-update.service >/dev/null 2>&1 || :
fi
systemctl daemon-reload >/dev/null 2>&1 || :
# enabled through /etc (not a wants link in the package), so it can be
# switched off at boot like any service. The service installs the Android
# app itself once App Support runs.
if [ "$1" -eq 1 ]; then
    systemctl enable --now sfbridge >/dev/null 2>&1 || :
fi

%preun
if [ "$1" -eq 0 ]; then
    if loginctl list-sessions 2>/dev/null | grep -q seat0; then
        systemctl-user stop %{name}-update.timer %{name}-update.service >/dev/null 2>&1 || :
    fi
    systemctl --global disable %{name}-update.timer >/dev/null 2>&1 || :
fi
if [ "$1" -eq 0 ]; then
    # stop the service first, so it does not install the app again
    systemctl disable --now sfbridge >/dev/null 2>&1 || :
    # App Support commands can hang when Android is stuck, and the phone has
    # no timeout command (busybox without the applet): kill them after 30 s
    sfb_run() {
        "$@" >/dev/null 2>&1 &
        sfb_pid=$!
        ( sleep 30; kill -9 "$sfb_pid" ) >/dev/null 2>&1 &
        sfb_dog=$!
        wait "$sfb_pid" >/dev/null 2>&1 || :
        kill "$sfb_dog" >/dev/null 2>&1 || :
    }
    # the instance is the session user, defaultuser on Jolla phones
    if systemctl is-active --quiet appsupport@defaultuser; then
        sfb_run /usr/sbin/appsupport-attach cmd deviceidle whitelist -org.sfbridge
        if [ -x /usr/bin/apkd-uninstall ]; then
            sfb_run /usr/bin/apkd-uninstall org.sfbridge
        else
            sfb_run /usr/sbin/appsupport-attach pm uninstall org.sfbridge
        fi
    fi
fi

%postun
systemctl daemon-reload >/dev/null 2>&1 || :
if [ "$1" -ge 1 ]; then
    # the new service checks the Android app and updates it if needed
    systemctl try-restart sfbridge >/dev/null 2>&1 || :
fi

%files
%dir /usr/libexec/%{name}
/usr/libexec/%{name}/sfupdate-check
/usr/lib/systemd/user/%{name}-update.service
/usr/lib/systemd/user/%{name}-update.timer
%dir /usr/share/sfupdate
%dir /usr/share/sfupdate/repos.d
/usr/share/sfupdate/repos.d/%{name}
%defattr(-,root,root,-)
/usr/bin/sfbridge
/usr/lib/systemd/system/sfbridge.service
/usr/share/sfbridge
/usr/share/lipstick/eventswidgets/mediawidget.json
