package com.id6x.lightbridge;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayDeque;
import org.json.JSONObject;

final class BridgeProbe {
    static final long RECEIPT_TTL_MS = 6000;
    private final ArrayDeque<Request> pending = new ArrayDeque<>();
    private int acceptedSeq = -1;
    long received = -1;
    String factory = "unknown";
    String carlife = "unknown";

    private static final class Request {
        final int seq;
        final long timestamp;
        final long sentAt;
        final String action;

        Request(int seq, long timestamp, long sentAt, String action) {
            this.seq = seq;
            this.timestamp = timestamp;
            this.sentAt = sentAt;
            this.action = action;
        }
    }

    JSONObject make(String token, String session, int seq, long now, String action) throws Exception {
        JSONObject p = Proto.heartbeat(token, seq, session);
        long ts = p.getLong("ts");
        p.put("m", "probe");
        p.put("probe", action);
        p.put("probe_mac", ThemeLink.sign(token, "id6x-probe-v1\n" + message(session, seq, ts, action)));
        if (pending.size() == 8) pending.removeFirst();
        pending.addLast(new Request(seq, ts, now, action));
        return p;
    }

    boolean accept(JSONObject p, String token, String session, long now) throws Exception {
        if (!session.equals(p.optString("session_id"))) return false;
        int seq = p.optInt("seq", -1);
        long ts = p.optLong("ts", -1);
        String action = p.optString("probe");
        String oem = p.optString("factory");
        String car = p.optString("carlife");
        if (seq <= acceptedSeq || !valid(oem) || !valid(car) || !p.has("test_allowed")) return false;
        for (Request request : pending) {
            if (seq != request.seq || ts != request.timestamp || !action.equals(request.action)
                    || now - request.sentAt >= RECEIPT_TTL_MS) continue;
            String payload = "id6x-probe-ack-v1\n" + message(session, seq, ts, action)
                    + "\n" + oem + "\n" + car + "\n" + p.getBoolean("test_allowed");
            byte[] expected = ThemeLink.sign(token, payload).getBytes(StandardCharsets.US_ASCII);
            if (!MessageDigest.isEqual(expected, p.optString("mac").getBytes(StandardCharsets.US_ASCII))) return false;
            acceptedSeq = seq;
            received = now;
            factory = oem;
            carlife = car;
            return true;
        }
        return false;
    }

    boolean connected(long now) {
        return received >= 0 && now - received < RECEIPT_TTL_MS;
    }

    boolean guidanceActive(long now) {
        return connected(now) && ("active".equals(factory) || "active".equals(carlife));
    }

    void reset() {
        pending.clear();
        received = -1;
        acceptedSeq = -1;
        factory = carlife = "unknown";
    }

    private static boolean valid(String value) {
        return "active".equals(value) || "idle".equals(value) || "unknown".equals(value);
    }

    private static String message(String session, int seq, long timestamp, String action) {
        return session + "\n" + seq + "\n" + timestamp + "\n" + action;
    }
}
