package com.id6x.lightbridge;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.SystemClock;
import android.util.Base64;
import android.util.Log;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayDeque;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;
import org.json.JSONObject;

final class NavSync {
    static final String ACTION = "com.id6x.lightbridge.NAV_LINK_CHANGED";
    private static final String AMAP = "com.autonavi.amapauto";
    private static final String TAG = "LightBridgeNav";
    private static final int START_GUIDE = 10038;
    private static final int STOP_GUIDE = 10010;
    private final ArrayDeque<Sent> recent = new ArrayDeque<>();
    private String seen = "";
    private boolean guideSubmitted;
    private String guideName = "";
    private double guideLat;
    private double guideLon;
    private int lastAccepted = -1;
    private int lastLinkAck = -1;
    private boolean enabled;

    private static final class Sent {
        final int seq;
        final long ts;
        final long elapsed;
        Sent(int seq, long ts) {
            this.seq = seq;
            this.ts = ts;
            this.elapsed = SystemClock.elapsedRealtime();
        }
    }

    synchronized void configure(boolean enabled) {
        this.enabled = enabled;
        seen = "";
        guideSubmitted = false;
        reconnect();
    }

    synchronized void reconnect() {
        recent.clear();
        lastAccepted = lastLinkAck = -1;
        State.navLinkState = enabled ? "waiting" : "off";
        State.navLinkReceiptAt = 0;
        State.notifyChanged();
    }

    synchronized void addRequest(JSONObject packet, int seq, String token) throws Exception {
        String preference = enabled ? "on" : "off";
        long ts = packet.getLong("ts");
        String session = packet.getString("session_id");
        packet.put("nav_link", preference);
        packet.put("nav_link_mac", ThemeLink.sign(token, "id6x-nav-link-v1\n" + session + "\n" + seq + "\n" + ts + "\n" + preference));
        if (enabled) {
            packet.put("nav_sync", true);
            packet.put("nav_cancel", true);
            if (!seen.isEmpty()) packet.put("nav_seen", seen);
        }
        if (recent.size() == 16) recent.removeFirst();
        recent.addLast(new Sent(seq, ts));
    }

    private boolean recentlySent(int seq, long ts) {
        long now = SystemClock.elapsedRealtime();
        for (Sent sent : recent) {
            if (sent.seq == seq && sent.ts == ts && now - sent.elapsed < 4000) return true;
        }
        return false;
    }

    synchronized void acceptLink(JSONObject ack, String token, String session) throws Exception {
        String state = ack.optString("nav_link_state");
        if (!state.matches("off|waiting|standby|ready|error|not_selected|stopping|cleanup_error")) return;
        int seq = ack.optInt("seq", -1);
        long ts = ack.optLong("ts", -1);
        if (seq <= lastLinkAck || !recentlySent(seq, ts)) return;
        String payload = "id6x-nav-link-ack-v1\n" + session + "\n" + seq + "\n" + ts
                + "\n" + (enabled ? "on" : "off") + "\n" + state;
        if (!MessageDigest.isEqual(ThemeLink.sign(token, payload).getBytes(StandardCharsets.US_ASCII),
                ack.optString("nav_link_ack_mac").getBytes(StandardCharsets.US_ASCII))) return;
        lastLinkAck = seq;
        State.navLinkReceiptAt = SystemClock.elapsedRealtime();
        State.navLinkState = state;
        State.notifyChanged();
    }

    static boolean canDispatch() {
        String state = State.navLinkState;
        long at = State.navLinkReceiptAt;
        return at != 0 && SystemClock.elapsedRealtime() - at < 6000
                && ("ready".equals(state) || "standby".equals(state));
    }

    synchronized Intent accept(JSONObject outer, String token, String session, boolean cancelOnly) throws Exception {
        return accept(outer, token, session, cancelOnly, false);
    }

    synchronized Intent accept(JSONObject outer, String token, String session, boolean cancelOnly,
                               boolean keepMatchingGuide) throws Exception {
        if (!enabled || !canDispatch() || !"1".equals(outer.optString("v"))) return null;
        String sig = outer.optString("mac");
        String encoded = outer.optString("payload");
        if (!sig.matches("[a-f0-9]{64}") || encoded.length() > 1500) return null;
        byte[] payload = Base64.decode(encoded, Base64.NO_WRAP);
        Mac verifier = Mac.getInstance("HmacSHA256");
        verifier.init(new SecretKeySpec(token.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
        verifier.update("id6x-nav-v1\n".getBytes(StandardCharsets.UTF_8));
        byte[] expected = new byte[32];
        for (int i = 0; i < expected.length; i++) {
            expected[i] = (byte) Integer.parseInt(sig.substring(i * 2, i * 2 + 2), 16);
        }
        if (!MessageDigest.isEqual(expected, verifier.doFinal(payload))) return null;
        JSONObject body = new JSONObject(new String(payload, StandardCharsets.UTF_8));
        int seq = body.getInt("seq");
        long ts = body.getLong("ts");
        if (!session.equals(body.optString("session_id")) || seq <= lastAccepted) return null;
        if (!recentlySent(seq, ts)) return null;
        String id = body.getString("id");
        if (!id.matches("[a-f0-9]{24}") || id.equals(seen)) return null;
        String operation = body.optString("op");
        if ("cancel".equals(operation)) {
            if (!guideSubmitted) return null;
            lastAccepted = seq;
            seen = id;
            guideSubmitted = false;
            return guideBroadcast(STOP_GUIDE);
        }
        if (!operation.isEmpty() || cancelOnly) return null;
        String name = body.getString("name");
        double lat = body.getDouble("lat");
        double lon = body.getDouble("lon");
        if (name.isEmpty() || name.length() > 200 || !Double.isFinite(lat) || !Double.isFinite(lon)
                || Math.abs(lat) > 90 || Math.abs(lon) > 180 || (lat == 0 && lon == 0)) return null;
        lastAccepted = seq;
        seen = id;
        if (keepMatchingGuide && guideSubmitted && guideName.equals(name)
                && guideLat == lat && guideLon == lon) return null;
        guideSubmitted = true;
        guideName = name;
        guideLat = lat;
        guideLon = lon;
        return guideBroadcast(START_GUIDE).putExtra("POINAME", name)
                .putExtra("LAT", lat).putExtra("LON", lon).putExtra("DEV", 1);
    }

    private static Intent guideBroadcast(int operation) {
        return new Intent("AUTONAVI_STANDARD_BROADCAST_RECV")
                .setClassName(AMAP, AMAP + ".adapter.internal.AmapAutoBroadcastReceiver")
                .putExtra("KEY_TYPE", operation);
    }

    static void dispatch(Context context, Intent broadcast) {
        dispatch(context, broadcast, MainActivity.resumed, true);
    }

    static boolean isCancellation(Intent request) {
        return request.getIntExtra("KEY_TYPE", -1) == STOP_GUIDE;
    }

    static Uri destinationUri(Intent request) {
        return new Uri.Builder().scheme("androidauto").authority("navi")
                .appendQueryParameter("sourceApplication", "ID6XLightBridge")
                .appendQueryParameter("poiname", request.getStringExtra("POINAME"))
                .appendQueryParameter("lat", Double.toString(request.getDoubleExtra("LAT", 0)))
                .appendQueryParameter("lon", Double.toString(request.getDoubleExtra("LON", 0)))
                .appendQueryParameter("dev", "1").build();
    }

    static void dispatch(Context context, Intent broadcast, boolean openAmap, boolean notifyToOpen) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        if (isCancellation(broadcast)) {
            if (manager != null) manager.cancel(14);
            try {
                context.sendBroadcast(broadcast);
                State.event("已向高德提交取消导航请求");
                Log.i(TAG, "Cancellation sent to AMap Auto broadcast interface");
            } catch (RuntimeException e) {
                State.event("高德取消导航广播调用失败");
                Log.w(TAG, "Failed to send navigation cancellation", e);
            }
            return;
        }

        Intent open = new Intent(Intent.ACTION_VIEW, destinationUri(broadcast))
                .setPackage(AMAP).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        if (openAmap) {
            try {
                context.startActivity(open);
                State.event("已打开高德并提交原厂目的地");
                Log.i(TAG, "AMap Auto direct navigation activity requested");
                return;
            } catch (RuntimeException e) {
                Log.w(TAG, "Direct activity request failed, trying broadcast", e);
            }
        }

        try {
            context.sendBroadcast(broadcast);
            State.event("已向高德提交原厂目的地");
            Log.i(TAG, "Destination delivered to AMap Auto broadcast interface");
        } catch (RuntimeException e) {
            State.event("高德导航广播调用失败");
            Log.w(TAG, "Failed to deliver destination", e);
        }

        if (manager != null && notifyToOpen) {
            PendingIntent tap = PendingIntent.getActivity(context, 14, open,
                    PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
            manager.notify(14, new Notification.Builder(context, Proto.CH_TX)
                    .setSmallIcon(R.drawable.ic_stat)
                    .setContentTitle("已接收车机导航目的地")
                    .setContentText("如高德未开始导航，点此打开")
                    .setContentIntent(tap).setAutoCancel(true).setTimeoutAfter(30000)
                    .setVisibility(Notification.VISIBILITY_PRIVATE).build());
        }
    }
}
