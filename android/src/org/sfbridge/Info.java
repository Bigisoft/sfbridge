package org.sfbridge;

import android.app.Activity;
import android.os.Bundle;
import android.view.Gravity;
import android.widget.TextView;

/**
 * Launcher screen. It exists so companion apps that only list launchable apps
 * (such as Garmin Connect) can see and enable this app.
 */
public class Info extends Activity {
    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        TextView tv = new TextView(this);
        tv.setGravity(Gravity.CENTER);
        tv.setPadding(48, 48, 48, 48);
        tv.setTextSize(18);
        tv.setText("Sailfish notification bridge\n\n"
                + "Sailfish OS notifications are copied here so that watch apps "
                + "such as Garmin Connect can forward them.\n\n"
                + "Nothing to set up in this app.");
        setContentView(tv);
    }
}
