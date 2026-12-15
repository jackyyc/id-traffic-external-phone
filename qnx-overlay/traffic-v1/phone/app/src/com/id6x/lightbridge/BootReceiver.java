package com.id6x.lightbridge;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** 开机/升级后按已有设置恢复连接监测。 */
public final class BootReceiver extends BroadcastReceiver {

    @Override
    public void onReceive(Context context, Intent intent) {
        if (intent == null) {
            return;
        }
        String action = intent.getAction();
        if (!Intent.ACTION_BOOT_COMPLETED.equals(action)
                && !Intent.ACTION_MY_PACKAGE_REPLACED.equals(action)) {
            return;
        }
        Prefs prefs = new Prefs(context);
        if (!prefs.enabled()) {
            return;
        }
        try {
            Intent service = new Intent(context, SenderService.class);
            context.startForegroundService(service);
        } catch (Exception e) {
            State.event("开机自启失败: " + e);
        }
    }
}
