package com.id6x.lightbridge;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

public final class VehicleRestoreReceiver extends BroadcastReceiver {
    @Override public void onReceive(Context context, Intent intent) {
        if ("com.id6x.lightbridge.vehicle.RESTORE".equals(intent.getAction())) {
            VehicleBootReceiver.restore(context);
            setResultCode(Activity.RESULT_OK);
        }
    }
}
