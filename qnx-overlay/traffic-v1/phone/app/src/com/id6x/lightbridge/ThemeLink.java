package com.id6x.lightbridge;

import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.util.Locale;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** Authenticated theme commands share the established sender socket and sequence. */
final class ThemeLink {
    static final String ACTION = "com.id6x.lightbridge.THEME";
    static final String GET = "get";

    static boolean isLayout(String value) {
        return "left".equals(value) || "center".equals(value) || "right".equals(value);
    }

    static String label(String layout) {
        if ("left".equals(layout)) return "左侧";
        if ("center".equals(layout)) return "中央";
        if ("right".equals(layout)) return "右侧";
        return "等待车机确认";
    }

    static String sign(String token, String payload) throws GeneralSecurityException {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(token.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
        StringBuilder hex = new StringBuilder(64);
        for (byte b : mac.doFinal(payload.getBytes(StandardCharsets.UTF_8))) {
            hex.append(String.format(Locale.ROOT, "%02x", b & 255));
        }
        return hex.toString();
    }

    static void signRequest(JSONObject packet, String token, String request) throws Exception {
        packet.put("theme", request);
        packet.put("theme_mac", sign(token, "id6x-theme-request-v1\n" + packet.getString("session_id")
                + "\n" + packet.getInt("seq") + "\n" + packet.getLong("ts") + "\n" + request));
    }

    static boolean authenticReply(JSONObject packet, String token, String session, int seq, long ts,
                                   String request) throws GeneralSecurityException {
        String applied = packet.optString("applied");
        String layout = packet.optString("layout");
        String result = packet.optString("result");
        int active = packet.optInt("active", -1);
        if (!session.equals(packet.optString("session_id")) || seq != packet.optInt("seq", -1)
                || ts != packet.optLong("ts", -1) || !request.equals(packet.optString("request"))
                || !isLayout(layout) || (!applied.isEmpty() && !isLayout(applied))
                || active < 0 || active > 1 || result.indexOf('\n') >= 0) return false;
        String payload = "id6x-theme-reply-v1\n" + session + "\n" + seq + "\n" + ts + "\n" + request
                + "\n" + layout + "\n" + applied + "\n" + result + "\n" + active;
        return MessageDigest.isEqual(sign(token, payload).getBytes(StandardCharsets.US_ASCII),
                packet.optString("mac").getBytes(StandardCharsets.US_ASCII));
    }
}
