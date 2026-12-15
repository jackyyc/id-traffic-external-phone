package com.id6x.lightbridge;

import org.json.JSONException;
import org.json.JSONObject;

/** 协议常量与小包构造。UDP 单包控制在 512 字节以内。 */
final class Proto {

    static final String VERSION = "1.2";

    static final String ACTION_AMAP = "AUTONAVI_STANDARD_BROADCAST_SEND";

    static final int PORT_DEFAULT = 47800;

    static final String CH_TX = "bridge_tx";

    private Proto() {
    }

    static JSONObject heartbeat(String token, int seq, String sessionId) throws JSONException {
        JSONObject o = new JSONObject();
        o.put("m", "hb");
        o.put("session_id", sessionId);
        o.put("v", VERSION);
        o.put("tok", token);
        o.put("seq", seq);
        o.put("ts", System.currentTimeMillis());
        return o;
    }


}
