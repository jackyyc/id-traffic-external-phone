package com.id6x.lightbridge;

import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.os.Handler;
import android.util.Log;

import java.util.function.BooleanSupplier;

/** Android-only launch path for the ICAS3 vehicle bridge, not the phone bridge. */
final class VehicleGuide implements VehicleGuideQueue.Transport<Intent> {
    private static final String TAG = "VehicleGuide";
    private static final String PACKAGE = "com.autonavi.amapauto";
    private static final String MAIN = PACKAGE + ".MainMapActivity";
    private static final long WARMUP_MS = 10_000L; // The verified S2995 cold-start interval.
    private static final int REQUEST_WARM = 0x4601;
    private static final int REQUEST_DESTINATION = 0x4602;

    private final Context context;
    private final VehicleGuideQueue<Intent> queue;

    VehicleGuide(Context context, Handler handler) {
        this.context = context;
        queue = new VehicleGuideQueue<>(new VehicleGuideQueue.Scheduler() {
            @Override public void after(Runnable work, long delayMs) { handler.postDelayed(work, delayMs); }
            @Override public void remove(Runnable work) { handler.removeCallbacks(work); }
        }, this, WARMUP_MS);
    }

    void submit(Intent request, boolean foreground, BooleanSupplier eligible) {
        if (NavSync.isCancellation(request)) {
            if (eligible.getAsBoolean()) queue.cancel(request);
        } else {
            queue.start(request, foreground, eligible);
        }
    }

    void discardPending() {
        queue.discardPending();
    }

    private Intent mainMap(String action) {
        return new Intent(action).setClassName(PACKAGE, MAIN).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
    }

    private boolean sendOnce(Intent action, int requestCode) {
        PendingIntent pending = null;
        try {
            pending = PendingIntent.getActivity(context, requestCode, action,
                    PendingIntent.FLAG_ONE_SHOT | PendingIntent.FLAG_IMMUTABLE);
            pending.send();
            return true;
        } catch (PendingIntent.CanceledException | RuntimeException failure) {
            // Never fall back to a launch that can switch the OEM screen automatically.
            Log.w(TAG, "System launch failed: " + failure.getClass().getSimpleName());
            State.event("高德后台联动请求未提交");
            return false;
        } finally {
            if (pending != null) {
                try {
                    pending.cancel();
                } catch (RuntimeException failure) {
                    Log.w(TAG, "One-shot token cleanup failed: " + failure.getClass().getSimpleName());
                }
            }
        }
    }

    @Override public boolean warmMainMap() {
        boolean sent = sendOnce(mainMap(Intent.ACTION_MAIN), REQUEST_WARM);
        if (sent) {
            Log.i(TAG, "AMap warm-up requested; waiting before destination");
            State.event("正在预热高德后台导航");
        }
        return sent;
    }

    @Override public boolean launch(Intent request, boolean foreground) {
        Intent destination = mainMap(Intent.ACTION_VIEW).setData(NavSync.destinationUri(request)
                .buildUpon().appendQueryParameter("style", "0").build());
        if (!foreground) {
            if (!sendOnce(destination, REQUEST_DESTINATION)) return false;
            Log.i(TAG, "AMap background destination submitted");
            State.event("已向后台高德提交目的地");
            return true;
        }
        try {
            context.startActivity(destination);
            Log.i(TAG, "AMap foreground explicitly requested");
            State.event("已向前台高德提交目的地");
            return true;
        } catch (RuntimeException failure) {
            Log.w(TAG, "Foreground launch failed: " + failure.getClass().getSimpleName());
            State.event("高德前台联动请求未提交");
            return false;
        }
    }

    @Override public void stop(Intent request) {
        NavSync.dispatch(context, request, false, false);
    }
}
