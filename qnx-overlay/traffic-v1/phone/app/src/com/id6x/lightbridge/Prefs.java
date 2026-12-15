package com.id6x.lightbridge;

import android.content.Context;
import android.content.SharedPreferences;

/** 所有可调参数集中在这里，服务与界面都只通过它读写。 */
final class Prefs {

    private final SharedPreferences sp;

    Prefs(Context context) {
        sp = context.getApplicationContext().getSharedPreferences("bridge", Context.MODE_PRIVATE);
        if (sp.contains("longTest")) {
            SharedPreferences.Editor upgrade = sp.edit().remove("longTest");
            // A record-only service did not have permission from the user to resume sending.
            if (sp.getBoolean("longTest", false)) {
                upgrade.putBoolean("enabled", false);
            }
            upgrade.apply();
        }
    }

    boolean autoRelay() {
        return sp.getBoolean("autoRelay", false);
    }

    void setAutoRelay(boolean auto) {
        sp.edit().putBoolean("autoRelay", auto).apply();
    }

    /** 用户主动启动过桥接；开机自启只在这个标记为真时生效。 */
    boolean enabled() {
        return sp.getBoolean("enabled", false);
    }

    void setEnabled(boolean enabled) {
        sp.edit().putBoolean("enabled", enabled).apply();
    }

    boolean navLinkEnabled() {
        return sp.getBoolean("navLink", false);
    }

    void setNavLinkEnabled(boolean enabled) {
        sp.edit().putBoolean("navLink", enabled).apply();
    }

    /** "auto" 表示取当前 Wi-Fi 网关（车机热点网关），也可以写死一个 IP。 */
    String host() {
        return sp.getString("host", "auto");
    }

    void setHost(String host) {
        sp.edit().putString("host", host == null || host.trim().isEmpty() ? "auto" : host.trim()).apply();
    }

    int port() {
        return sp.getInt("port", Proto.PORT_DEFAULT);
    }

    void setPort(int port) {
        sp.edit().putInt("port", port).apply();
    }

    String token() {
        return sp.getString("token", "");
    }

    void setToken(String token) {
        sp.edit().putString("token", token == null ? "" : token.trim()).apply();
    }

    boolean keepAwake() {
        return sp.getBoolean("keepAwake", false);
    }

    void setKeepAwake(boolean keepAwake) {
        sp.edit().putBoolean("keepAwake", keepAwake).apply();
    }

    /** 诊断模式：把收到的所有 KEY_TYPE 都记进日志（默认只看 60073）。 */
    boolean debugAll() {
        return sp.getBoolean("debugAll", false);
    }

    void setDebugAll(boolean debugAll) {
        sp.edit().putBoolean("debugAll", debugAll).apply();
    }

    boolean seenWelcome() {
        return sp.getBoolean("seenWelcome", false);
    }

    void setSeenWelcome() {
        sp.edit().putBoolean("seenWelcome", true).apply();
    }
}
