package com.id6x.lightbridge;

import android.os.Handler;
import android.os.Looper;
import android.util.Log;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicBoolean;

/** 进程内状态总线：服务写、界面读，避免引入额外依赖。 */
final class State {

    interface Listener {
        void onStateChanged();
    }

    private static final String TAG = "LightBridge";
    private static final Handler MAIN = new Handler(Looper.getMainLooper());
    private static final List<Listener> LISTENERS = new CopyOnWriteArrayList<>();
    private static final ArrayDeque<String> EVENTS = new ArrayDeque<>();
    private static final AtomicBoolean PENDING = new AtomicBoolean(false);

    static volatile boolean txRunning;
    static volatile boolean manualRequested;
    static volatile boolean connected;
    static volatile boolean relaying;
    static volatile String connectionText = "正在启动";
    static volatile long lastCaptureMs;
    static volatile long lastAckMs;
    static volatile int captured;
    static volatile int forwarded;
    static volatile int acks;
    static volatile int lastRttMs = -1;
    static volatile String resolvedHost = "";
    static volatile String lastError = "";
    static volatile boolean themePending;
    static volatile String themeLayout = "";
    static volatile String themeMessage = "";
    static volatile boolean displayTestRunning;
    static volatile String displayTestMessage = "";
    static volatile String navLinkState = "off";
    static volatile long navLinkReceiptAt;

    private State() {
    }

    static void addListener(Listener listener) {
        if (!LISTENERS.contains(listener)) {
            LISTENERS.add(listener);
        }
    }

    static void removeListener(Listener listener) {
        LISTENERS.remove(listener);
    }

    static void notifyChanged() {
        if (PENDING.compareAndSet(false, true)) {
            MAIN.post(() -> {
                PENDING.set(false);
                for (Listener listener : LISTENERS) {
                    try {
                        listener.onStateChanged();
                    } catch (Exception ignored) {
                    }
                }
            });
        }
    }

    static void event(String message) {
        String line = time() + "  " + message;
        Log.i(TAG, message);
        synchronized (EVENTS) {
            EVENTS.addFirst(line);
            while (EVENTS.size() > 60) {
                EVENTS.removeLast();
            }
        }
        notifyChanged();
    }

    static List<String> recentEvents(int max) {
        ArrayList<String> out = new ArrayList<>();
        synchronized (EVENTS) {
            int skip = Math.max(0, EVENTS.size() - max);
            int index = 0;
            // EVENTS 是“最新在前”，界面按时间正序展示
            for (String line : EVENTS) {
                if (index++ < skip) {
                    continue;
                }
                out.add(0, line);
            }
            while (out.size() > max) {
                out.remove(0);
            }
        }
        return out;
    }

    static void clearEvents() {
        synchronized (EVENTS) {
            EVENTS.clear();
        }
        notifyChanged();
    }

    static String ago(long atMs) {
        if (atMs <= 0) {
            return "—";
        }
        long delta = Math.max(0, System.currentTimeMillis() - atMs);
        if (delta < 1000) {
            return delta + "ms 前";
        }
        if (delta < 60_000) {
            return String.format(java.util.Locale.US, "%.1fs 前", delta / 1000.0);
        }
        return (delta / 60_000) + "min 前";
    }

    static String time() {
        return new java.text.SimpleDateFormat("HH:mm:ss", java.util.Locale.US)
                .format(new java.util.Date());
    }
}
