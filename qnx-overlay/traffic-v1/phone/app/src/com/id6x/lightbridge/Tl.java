package com.id6x.lightbridge;

import android.content.Intent;
import android.os.Bundle;

import org.json.JSONException;
import org.json.JSONObject;

import java.util.Set;

/** 一条红绿灯广播的数据快照。字段名与高德 Intent extras 保持一致。 */
final class Tl {

    static final int KEY_TYPE = 60073;

    int keyType = KEY_TYPE;
    int status = -1;       // trafficLightStatus
    int dir = -1;          // dir
    int red = -1;          // redLightCountDownSeconds
    int green = -1;        // greenLightLastSecond
    int wait = -1;         // waitRound

    long capturedElapsed;
    long capturedAt;       // 手机侧 System.currentTimeMillis()
    long rxElapsed;        // 车机侧 elapsedRealtime()
    int seq;
    String raw = "";

    /** 从高德发出的隐式广播里取字段；不是 60073 则返回 null。 */
    static Tl fromBroadcast(Intent intent) {
        return fromBroadcast(intent, true);
    }

    static Tl fromBroadcast(Intent intent, boolean includeRaw) {
        if (intent == null || !Proto.ACTION_AMAP.equals(intent.getAction())) {
            return null;
        }
        Bundle extras = intent.getExtras();
        if (extras == null) {
            return null;
        }
        int keyType = asInt(extras.get("KEY_TYPE"), Integer.MIN_VALUE);
        if (keyType != KEY_TYPE) {
            return null;
        }
        Tl tl = new Tl();
        tl.keyType = keyType;
        tl.status = asInt(extras.get("trafficLightStatus"), -1);
        tl.dir = asInt(extras.get("dir"), -1);
        tl.red = asInt(extras.get("redLightCountDownSeconds"), -1);
        tl.green = asInt(extras.get("greenLightLastSecond"), -1);
        tl.wait = asInt(extras.get("waitRound"), -1);
        tl.capturedElapsed = android.os.SystemClock.elapsedRealtime();
        tl.capturedAt = System.currentTimeMillis();
        if (includeRaw) tl.raw = dump(extras);
        return tl;
    }

    /** 红灯倒计时优先；高德在绿灯阶段也复用 redLightCountDownSeconds。 */
    int countdown() {
        if (red >= 0) {
            return red;
        }
        if (green >= 0) {
            return green;
        }
        return -1;
    }

    JSONObject toJson(String token, int seq, String sessionId, long ageMs) throws JSONException {
        JSONObject o = new JSONObject();
        o.put("m", "tl");
        o.put("v", Proto.VERSION);
        o.put("tok", token);
        o.put("session_id", sessionId);
        o.put("age_ms", ageMs);
        o.put("seq", seq);
        o.put("ts", System.currentTimeMillis());
        o.put("kt", keyType);
        o.put("st", status);
        o.put("dir", dir);
        o.put("red", red);
        o.put("green", green);
        o.put("wait", wait);
        return o;
    }

    static Tl fromJson(JSONObject o) {
        Tl tl = new Tl();
        tl.keyType = o.optInt("kt", KEY_TYPE);
        tl.status = o.optInt("st", -1);
        tl.dir = o.optInt("dir", -1);
        tl.red = o.optInt("red", -1);
        tl.green = o.optInt("green", -1);
        tl.wait = o.optInt("wait", -1);
        tl.seq = o.optInt("seq", -1);
        tl.rxElapsed = android.os.SystemClock.elapsedRealtime();
        return tl;
    }

    String debugLine() {
        return "st=" + status + " red=" + red + " green=" + green
                + " dir=" + dir + " wait=" + wait;
    }

    private static int asInt(Object value, int fallback) {
        if (value instanceof Number) {
            return ((Number) value).intValue();
        }
        if (value instanceof String) {
            try {
                return Integer.parseInt(((String) value).trim());
            } catch (NumberFormatException ignored) {
                return fallback;
            }
        }
        return fallback;
    }

    private static String dump(Bundle extras) {
        StringBuilder sb = new StringBuilder();
        try {
            Set<String> keys = extras.keySet();
            for (String key : keys) {
                Object value = extras.get(key);
                sb.append(key).append('=').append(value).append(' ');
                if (sb.length() > 420) {
                    sb.append('…');
                    break;
                }
            }
        } catch (Exception ignored) {
        }
        return sb.toString().trim();
    }
}
