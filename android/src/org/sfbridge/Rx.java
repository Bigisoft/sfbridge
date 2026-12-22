package org.sfbridge;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.util.Base64;

import java.nio.charset.StandardCharsets;

/**
 * Receives Sailfish notifications from the sfbridge service on the Sailfish side
 * and re-posts them as Android notifications, so companion apps such as
 * Garmin Connect forward them to a watch.
 *
 * Extras are Base64 (UTF-8) so any text survives the shell hop unchanged:
 *   id    - stable key of the Sailfish notification
 *   app   - display name of the Sailfish app (shown as sub-text)
 *   title - notification title
 *   body  - notification text
 *   kind  - optional; "call" for a ringing call (own channel, call icon,
 *           kept until the call stops ringing)
 */
public class Rx extends BroadcastReceiver {
    private static final String CHANNEL = "sfbridge";
    private static final String CALL_CHANNEL = "sfbridge-calls";
    private static final String TAG = "sf";

    @Override
    public void onReceive(Context ctx, Intent intent) {
        NotificationManager nm = ctx.getSystemService(NotificationManager.class);
        if (nm == null || intent == null || intent.getAction() == null) {
            return;
        }
        String id = decode(intent.getStringExtra("id"));
        if (id.isEmpty()) {
            return;
        }
        int nid = id.hashCode();

        if ("org.sfbridge.CANCEL".equals(intent.getAction())) {
            nm.cancel(TAG, nid);
            return;
        }

        ensureChannel(nm);
        String app = decode(intent.getStringExtra("app"));
        String title = decode(intent.getStringExtra("title"));
        String body = decode(intent.getStringExtra("body"));
        boolean call = "call".equals(decode(intent.getStringExtra("kind")));
        if (title.isEmpty()) {
            title = app.isEmpty() ? "Sailfish" : app;
        }

        Notification.Builder b = new Notification.Builder(ctx, call ? CALL_CHANNEL : CHANNEL)
                .setSmallIcon(call ? android.R.drawable.stat_sys_phone_call : android.R.drawable.stat_notify_chat)
                .setContentTitle(title)
                .setContentText(body)
                .setStyle(new Notification.BigTextStyle().bigText(body))
                // "transport" makes App Support skip copying this back into
                // Sailfish (no duplicate); Garmin Connect still forwards it.
                .setCategory(Notification.CATEGORY_TRANSPORT)
                .setShowWhen(true)
                .setWhen(System.currentTimeMillis())
                .setAutoCancel(true);
        if (call) {
            // stays until the Sailfish side cancels it when the call stops ringing
            b.setOngoing(true).setAutoCancel(false);
        }
        if (!app.isEmpty()) {
            b.setSubText(app);
        }
        nm.notify(TAG, nid, b.build());
    }

    private static void ensureChannel(NotificationManager nm) {
        if (nm.getNotificationChannel(CALL_CHANNEL) == null) {
            NotificationChannel calls = new NotificationChannel(
                    CALL_CHANNEL, "Incoming calls", NotificationManager.IMPORTANCE_HIGH);
            calls.setDescription("Ringing calls on Sailfish OS, for the watch");
            calls.setSound(null, null);
            calls.enableVibration(false);
            nm.createNotificationChannel(calls);
        }
        if (nm.getNotificationChannel(CHANNEL) != null) {
            return;
        }
        NotificationChannel ch = new NotificationChannel(
                CHANNEL, "Sailfish notifications", NotificationManager.IMPORTANCE_DEFAULT);
        ch.setDescription("Notifications copied from Sailfish OS");
        // Sailfish already played its own sound; stay quiet on the Android side.
        ch.setSound(null, null);
        ch.enableVibration(false);
        nm.createNotificationChannel(ch);
    }

    private static String decode(String b64) {
        if (b64 == null || b64.isEmpty()) {
            return "";
        }
        try {
            return new String(Base64.decode(b64, Base64.DEFAULT), StandardCharsets.UTF_8);
        } catch (IllegalArgumentException e) {
            return "";
        }
    }
}
