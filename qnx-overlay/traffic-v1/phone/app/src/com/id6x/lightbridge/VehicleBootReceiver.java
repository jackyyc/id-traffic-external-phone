package com.id6x.lightbridge;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;

public final class VehicleBootReceiver extends BroadcastReceiver {
    @Override public void onReceive(Context context, Intent intent) {
        String action = intent.getAction();
        if (!Intent.ACTION_BOOT_COMPLETED.equals(action) && !Intent.ACTION_MY_PACKAGE_REPLACED.equals(action)) return;
        restore(context);
    }

    static void restore(Context context) {
        SharedPreferences settings = VehicleActivity.settings(context);
        if (settings.getBoolean("enabled", false) && settings.getBoolean("boot", true)) {
            context.startForegroundService(new Intent(context, VehicleSender.class));
        }
    }
}
