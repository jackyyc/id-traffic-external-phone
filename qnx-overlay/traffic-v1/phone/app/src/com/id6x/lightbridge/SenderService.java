package com.id6x.lightbridge;

import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;

import org.json.JSONObject;

import java.io.IOException;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.SocketTimeoutException;
import java.nio.charset.StandardCharsets;
import java.util.Objects;
import java.util.Set;
import java.util.UUID;

/**
 * 手机端：以前台服务持有动态广播接收器，抓取高德车机版发出的
 * AUTONAVI_STANDARD_BROADCAST_SEND / KEY_TYPE=60073，经 UDP 发往车机。
 */
public final class SenderService extends Service {

    private static final String TAG = "LightBridgeTx";
    static final String MANUAL_START = "com.id6x.lightbridge.MANUAL_START";
    static final String MANUAL_STOP = "com.id6x.lightbridge.MANUAL_STOP";
    static final String MODE_CHANGED = "com.id6x.lightbridge.RELAY_MODE";
    static final String CHECK = "com.id6x.lightbridge.CHECK_CONNECTION";
    private static final long RETRY_WIFI_MS = 15000;
    private static final long HEARTBEAT_MS = 2000L;
    private static final long RESOLVE_MS = 5000L;
    private static final long NOTIFY_MS = 5000L;

    private static final long MAX_SOURCE_AGE_MS = 5000L;
    private volatile String sessionId;
    private final BridgeProbe probe = new BridgeProbe();
    private final Object networkSignal = new Object();
    private ConnectivityManager connectivity;
    private int networkRevision;
    private long nextProbe;
    private long probeDelay = HEARTBEAT_MS;
    private long legacyAck = -1;
    private int heartbeatSeq = -1;
    private long heartbeatTimestamp;
    private boolean registeredNetworkCallback;
    private final ConnectivityManager.NetworkCallback wifiCallback = new ConnectivityManager.NetworkCallback() {
        @Override public void onAvailable(Network network) { wakeNetwork(); }
        @Override public void onLost(Network network) { wakeNetwork(); }
        @Override public void onLinkPropertiesChanged(Network network, LinkProperties properties) { wakeNetwork(); }
    };
    private final Object pendingLock = new Object();
    private Tl pendingOff;
    private Tl pendingLight;
    private final DisplayTest displayTest = new DisplayTest();
    private boolean testWithdrawal;
    private int lastTestSeq;
    private long lastTestAckElapsed;
    private volatile ThemeRequest themeRequest;

    private static final class ThemeRequest {
        final String command;
        final boolean startTest;
        final long expires = SystemClock.elapsedRealtime() + 6500;
        int seq;
        long ts;
        boolean testGranted;

        ThemeRequest(String command, boolean startTest) {
            this.command = command;
            this.startTest = startTest;
        }
    }

    private void offerLatest(Tl light) {
        synchronized (pendingLock) {
            if (!State.relaying || displayTest.active() || testWithdrawal) return;
            if (light.status != 1 && light.status != 2 && light.status != 4 || light.red < 0) {
                pendingOff = light;
                pendingLight = null;
            } else {
                pendingLight = light;
            }
        }
    }

    private Tl takeLatest() {
        synchronized (pendingLock) {
            if (pendingOff != null) {
                Tl light = pendingOff;
                pendingOff = null;
                return light;
            }
            Tl light = pendingLight;
            pendingLight = null;
            return light;
        }
    }

    private void queueTheme(String command, boolean startTest) {
        if (themeRequest != null) return;
        if (!ThemeLink.GET.equals(command) && !ThemeLink.isLayout(command)) return;
        State.themePending = true;
        State.themeMessage = "等待车机回执…";
        if (startTest) State.displayTestMessage = "检查车机和当前转发手机…";
        themeRequest = new ThemeRequest(command, startTest);
        State.notifyChanged();
    }

    private void finishTheme(String message) {
        ThemeRequest request = themeRequest;
        if (request != null && request.startTest && !State.displayTestRunning) State.displayTestMessage = message;
        State.themeMessage = message;
        State.themePending = false;
        themeRequest = null;
        State.notifyChanged();
    }

    private void startDisplayTest(long now) {
        synchronized (pendingLock) {
            pendingOff = pendingLight = null;
            testWithdrawal = false;
            displayTest.start(now);
        }
        lastTestSeq = 0;
        lastTestAckElapsed = now;
        State.displayTestRunning = true;
        State.displayTestMessage = "红灯测试 100 秒";
    }

    private void stopDisplayTest(String message) {
        synchronized (pendingLock) {
            if (!displayTest.active()) return;
            displayTest.stop();
            testWithdrawal = true;
        }
        State.displayTestRunning = false;
        State.displayTestMessage = message;
        State.notifyChanged();
    }

    private boolean stepDisplayTest(long now) {
        int next;
        synchronized (pendingLock) {
            if (testWithdrawal) {
                testWithdrawal = false;
                next = DisplayTest.WITHDRAW;
            } else {
                if (!displayTest.active()) return false;
                next = displayTest.step(now);
            }
        }
        if (next == DisplayTest.NONE) return true;
        Tl tl = new Tl();
        tl.status = next < 0 ? -1 : 1;
        tl.red = next;
        tl.capturedElapsed = now;
        sendTl(tl, true);
        if (next >= 0) {
            State.displayTestMessage = "红灯测试 " + next + " 秒";
        } else if (State.displayTestRunning) {
            State.displayTestRunning = false;
            State.displayTestMessage = "测试完成，已发送撤下卡片";
        }
        State.notifyChanged();
        return true;
    }

    private Prefs prefs;
    private BroadcastReceiver amapReceiver;
    private Thread netThread;
    private volatile boolean running;
    private volatile String host = "";
    private int port = Proto.PORT_DEFAULT;
    private String token = "";
    private volatile DatagramSocket socket;
    private PowerManager.WakeLock wakeLock;
    private long lastSentElapsed;
    private long lastResolveElapsed;
    private long lastNotifyElapsed;
    private int seq;
    private final NavSync navSync = new NavSync();
    private volatile int navRevision;
    private int networkNavRevision = -1;
    private InetAddress replyHost;
    private final Handler handler = new Handler(Looper.getMainLooper());

    @Override
    public void onCreate() {
        super.onCreate();
        prefs = new Prefs(this);
        Notifications.ensureChannels(this);
        startForegroundCompat();

        host = Net.bridgeHost(prefs);
        port = prefs.port();
        token = prefs.token();
        State.resolvedHost = host;
        State.lastError = "";
        State.txRunning = true;
        amapReceiver = new BroadcastReceiver() {
            @Override
            public void onReceive(Context context, Intent intent) {
                if (!State.relaying) return;
                Tl tl = Tl.fromBroadcast(intent);
                if (tl != null) {
                    State.lastCaptureMs = tl.capturedAt;
                    State.captured++;
                    offerLatest(tl);
                    if (prefs.debugAll()) {
                        State.event("广播 60073 " + tl.debugLine());
                    }
                    State.notifyChanged();
                } else if (prefs.debugAll()) {
                    logOther(intent);
                }
            }
        };
        registerAmapReceiver();

        running = true;
        State.manualRequested = false;
        State.connected = false;
        State.relaying = false;
        registerWifiCallback();
        State.event("手机桥已启动，等待车机");
        netThread = new Thread(this::netLoop, "tx-udp");
        netThread.start();
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null) {
            String action = intent.getAction();
            if (NavSync.ACTION.equals(action)) {
                navRevision++;
                State.navLinkState = prefs.navLinkEnabled() ? "waiting" : "off";
                State.navLinkReceiptAt = 0;
                State.notifyChanged();
            }
            if (ThemeLink.ACTION.equals(action)) queueTheme(intent.getStringExtra("layout"), false);
            if (DisplayTest.START.equals(action) && !State.displayTestRunning) queueTheme(ThemeLink.GET, true);
            if (DisplayTest.STOP.equals(action)) stopDisplayTest("已停止测试，正在撤下卡片");
            if (MANUAL_START.equals(action) && !prefs.autoRelay()) {
                State.manualRequested = true;
                prefs.setEnabled(true);
            } else if (MANUAL_STOP.equals(action) || MODE_CHANGED.equals(action)) {
                State.manualRequested = false;
                if (MANUAL_STOP.equals(action)) prefs.setEnabled(false);
            }
            wakeNetwork();
            State.notifyChanged();
        }
        return START_STICKY;
    }

    private void registerAmapReceiver() {
        IntentFilter filter = new IntentFilter(Proto.ACTION_AMAP);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            registerReceiver(amapReceiver, filter, Context.RECEIVER_EXPORTED);
        } else {
            registerReceiver(amapReceiver, filter);
        }
    }

    private void startForegroundCompat() {
        String title = "红绿灯桥 · 连接中";
        String text = "等待车机 Wi-Fi";
        android.app.Notification notification = Notifications.build(
                this, Proto.CH_TX, title, text);
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                startForeground(Notifications.ID_TX, notification,
                        ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
            } else {
                startForeground(Notifications.ID_TX, notification);
            }
        } catch (Exception e) {
            State.event("手机端 startForeground 失败: " + e);
            try {
                startForeground(Notifications.ID_TX, notification);
            } catch (Exception ignored) {
            }
        }
    }

    private void acquireWakeLock() {
        if (!prefs.keepAwake() || wakeLock != null) {
            return;
        }
        try {
            PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
            if (pm != null) {
                wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "LightBridge:tx");
                wakeLock.setReferenceCounted(false);
                wakeLock.acquire();
                State.event("已持有 CPU 唤醒锁（费电）");
            }
        } catch (Exception e) {
            State.event("唤醒锁失败: " + e);
        }
    }

    private void registerWifiCallback() {
        connectivity = getSystemService(ConnectivityManager.class);
        if (connectivity == null) return;
        try {
            NetworkRequest request = new NetworkRequest.Builder()
                    .addTransportType(NetworkCapabilities.TRANSPORT_WIFI).build();
            connectivity.registerNetworkCallback(request, wifiCallback);
            registeredNetworkCallback = true;
        } catch (RuntimeException e) {
            State.event("Wi-Fi 变化监听不可用，使用间隔检查");
        }
    }

    private void wakeNetwork() {
        synchronized (networkSignal) {
            networkRevision++;
            networkSignal.notifyAll();
        }
    }

    private void setRelaying(boolean enabled) {
        synchronized (pendingLock) {
            if (State.relaying == enabled) return;
            State.relaying = enabled;
            pendingLight = pendingOff = null;
        }
        lastSentElapsed = 0;
        nextProbe = 0;
        if (enabled) acquireWakeLock();
        else if (wakeLock != null) {
            if (wakeLock.isHeld()) wakeLock.release();
            wakeLock = null;
        }
        State.notifyChanged();
    }

    private void resetTransport() {
        setRelaying(false);
        State.connected = false;
        legacyAck = -1;
        heartbeatSeq = -1;
        probe.reset();
        nextProbe = 0;
        probeDelay = HEARTBEAT_MS;
        replyHost = null;
        if (displayTest.active()) {
            stopDisplayTest("车机连接中断，测试已停止");
            synchronized (pendingLock) { testWithdrawal = false; }
        }
    }

    private void netLoop() {
        Network boundNetwork = null;
        int observedRevision = -1;
        byte[] buffer = new byte[2048];
        DatagramPacket packet = new DatagramPacket(buffer, buffer.length);
        try {
            while (running) {
                long now = SystemClock.elapsedRealtime();
                int requestedRevision;
                synchronized (networkSignal) { requestedRevision = networkRevision; }
                boolean changed = observedRevision != requestedRevision;
                if (changed) {
                    observedRevision = requestedRevision;
                    lastResolveElapsed = 0;
                    nextProbe = 0;
                }
                ThemeRequest request = themeRequest;
                if (request != null && now >= request.expires) finishTheme("车机未回复，检查版本与连接");
                if (State.displayTestRunning && now - lastTestAckElapsed >= 4500) {
                    stopDisplayTest("车机回执中断，已停止测试");
                }

                if (socket == null || changed || now - lastResolveElapsed >= RESOLVE_MS) {
                    lastResolveElapsed = now;
                    Network network = Net.vehicleWifi(this);
                    String requestedHost = Net.bridgeHost(prefs);
                    int requestedPort = prefs.port();
                    String requestedToken = prefs.token();
                    if (socket == null || !Objects.equals(network, boundNetwork)
                            || !requestedHost.equals(host) || requestedPort != port || !requestedToken.equals(token)) {
                        if (socket != null && State.relaying) stopCurrentRelay(now);
                        closeSocket();
                        resetTransport();
                        boundNetwork = network;
                        host = requestedHost;
                        port = requestedPort;
                        token = requestedToken;
                        State.resolvedHost = host;
                        State.lastError = "";
                        if (network != null && Net.isUnicastVehicleHost(host) && !token.isEmpty()
                                && port > 0 && port <= 65535) {
                            try {
                                replyHost = InetAddress.getByName(host);
                                socket = Net.openVehicleSocket(this, network);
                                socket.setSoTimeout(250);
                                sessionId = UUID.randomUUID().toString().replace("-", "");
                                seq = 0;
                                networkNavRevision = -1;
                                if (themeRequest != null && themeRequest.seq != 0) finishTheme("连接已改变，请重试");
                            } catch (IOException | SecurityException e) {
                                closeSocket();
                                State.lastError = "连接失败：" + e.getMessage();
                            }
                        }
                    }
                    if (socket == null) {
                        publishConnection(network == null ? "等待车机 Wi-Fi" :
                                (State.lastError.isEmpty() ? "请检查连接设置" : "连接失败"));
                        synchronized (networkSignal) {
                            if (running && observedRevision == networkRevision) networkSignal.wait(RETRY_WIFI_MS);
                        }
                        continue;
                    }
                }

                int revision = navRevision;
                if (revision != networkNavRevision) {
                    navSync.configure(prefs.navLinkEnabled());
                    networkNavRevision = revision;
                    lastSentElapsed = 0;
                    nextProbe = 0;
                }

                boolean auto = prefs.autoRelay();
                boolean connected = probe.connected(now);
                boolean legacy = !connected && legacyAck >= 0 && now - legacyAck < BridgeProbe.RECEIPT_TTL_MS;
                boolean relay = auto ? probe.guidanceActive(now) : State.manualRequested && (connected || legacy);
                if (State.relaying && !relay && !connected) stopCurrentRelay(now);
                setRelaying(relay);
                State.connected = connected || legacy;
                String connection = "等待车机回执";
                if (connected) {
                    connection = auto ? "已连接 · 等待导航" : "已连接 · 手动待机";
                    if (auto && "unknown".equals(probe.factory) && "unknown".equals(probe.carlife)) {
                        connection = "已连接 · 导航状态待确认";
                    }
                } else if (legacy) {
                    connection = "旧版车机 · 手动待机";
                }
                publishConnection(relay ? "转发中" : connection);
                if (now >= nextProbe) {
                    request = themeRequest;
                    boolean wantsTest = State.displayTestRunning || request != null && request.startTest;
                    String action = wantsTest ? "test" : (relay ? "watch" : "stop");
                    sendProbe(now, action);
                    nextProbe = now + (connected || State.manualRequested ? HEARTBEAT_MS : probeDelay);
                    if (!connected) probeDelay = Math.min(RETRY_WIFI_MS, probeDelay * 2);
                }
                if ((relay || !auto && State.manualRequested) && now - lastSentElapsed >= HEARTBEAT_MS) {
                    sendHeartbeat();
                }
                if (State.connected) sendThemeRequest();
                if (!stepDisplayTest(now) && relay) {
                    // At most the withdrawal boundary and the latest light.
                    for (int i = 0; i < 2 && running; i++) {
                        Tl tl = takeLatest();
                        if (tl == null) break;
                        sendTl(tl, false);
                    }
                }

                try {
                    packet.setLength(buffer.length);
                    DatagramSocket receiving = socket;
                    if (receiving == null) break;
                    receiving.receive(packet);
                    handleAck(packet);
                } catch (SocketTimeoutException ignored) {
                    // Controls and light frames share the same socket.
                } catch (IOException e) {
                    if (running) State.lastError = "连接中断";
                    closeSocket();
                    resetTransport();
                }

                if (now - lastNotifyElapsed >= NOTIFY_MS) {
                    lastNotifyElapsed = now;
                    updateNotification();
                }
            }
        } catch (InterruptedException ignored) {
            Thread.currentThread().interrupt();
        } catch (Exception e) {
            if (running) {
                State.txRunning = false;
                State.lastError = "连接服务错误：" + e.getMessage();
                Log.w(TAG, "netLoop", e);
            }
        } finally {
            resetTransport();
            closeSocket();
            State.notifyChanged();
        }
    }

    private void publishConnection(String message) {
        if (message.equals(State.connectionText)) return;
        State.connectionText = message;
        State.notifyChanged();
        updateNotification();
    }

    private void stopCurrentRelay(long now) {
        if (socket == null) return;
        if (probe.connected(now)) {
            sendProbe(now, "stop");
        } else if (legacyAck >= 0) {
            Tl off = new Tl();
            off.status = -1;
            off.red = -1;
            off.capturedElapsed = now;
            sendTl(off, false);
        }
    }

    private void sendProbe(long now, String action) {
        try {
            JSONObject json = probe.make(token, sessionId, ++seq, now, action);
            if ("stop".equals(action)) navSync.addRequest(json, seq, token);
            send(json);
        } catch (Exception e) {
            if (running) State.lastError = "等待车机连接";
        }
    }

    private void send(JSONObject json) throws IOException {
        byte[] bytes = json.toString().getBytes(StandardCharsets.UTF_8);
        socket.send(new DatagramPacket(bytes, bytes.length, replyHost, port));
    }

    private void closeSocket() {
        DatagramSocket previous = socket;
        socket = null;
        if (previous != null) previous.close();
    }

    private void sendTl(Tl tl, boolean test) {
        try {
            long age = SystemClock.elapsedRealtime() - tl.capturedElapsed;
            if (age < 0 || age >= MAX_SOURCE_AGE_MS) return;
            JSONObject json = tl.toJson(token, ++seq, sessionId, age);
            if (test) {
                json.put("test", true);
                lastTestSeq = seq;
            } else {
                navSync.addRequest(json, seq, token);
            }
            send(json);
            State.forwarded++;
            State.notifyChanged();
        } catch (Exception e) {
            if (running) {
                State.lastError = String.valueOf(e);
                State.event("发送失败: " + e);
            }
        }
    }

    private void sendThemeRequest() {
        ThemeRequest request = themeRequest;
        if (request == null || request.seq != 0
                || request.startTest && probe.received >= 0 && !request.testGranted) return;
        if (!Net.isVehicleHost(host) || host.endsWith(".255")) {
            finishTheme("请连接车机热点并使用车机单播地址");
            return;
        }
        try {
            JSONObject packet = Proto.heartbeat(token, ++seq, sessionId);
            ThemeLink.signRequest(packet, token, request.command);
            send(packet);
            request.seq = seq;
            request.ts = packet.getLong("ts");
        } catch (Exception e) {
            finishTheme("主题请求发送失败");
        }
    }

    private void sendHeartbeat() {
        seq++;
        // 先记时间：发送失败时也不要每 300ms 重试一次
        lastSentElapsed = SystemClock.elapsedRealtime();
        try {
            JSONObject json = Proto.heartbeat(token, seq, sessionId);
            navSync.addRequest(json, seq, token);
            send(json);
            heartbeatSeq = seq;
            heartbeatTimestamp = json.getLong("ts");
        } catch (Exception e) {
            if (running) State.lastError = String.valueOf(e);
        }
    }

    private void handleAck(DatagramPacket packet) {
        try {
            String text = new String(packet.getData(), packet.getOffset(), packet.getLength(),
                    StandardCharsets.UTF_8);
            JSONObject json = new JSONObject(text);
            if (packet.getPort() != port || !packet.getAddress().equals(replyHost)) return;
            if ("probe_ack".equals(json.optString("m"))) {
                long now = SystemClock.elapsedRealtime();
                if (!probe.accept(json, token, sessionId, now)) return;
                State.lastError = "";
                probeDelay = HEARTBEAT_MS;
                ThemeRequest request = themeRequest;
                if ("test".equals(json.optString("probe")) && request != null && request.startTest) {
                    if (json.getBoolean("test_allowed")) request.testGranted = true;
                    else finishTheme("另一台手机正在转发，无法开始仪表测试");
                }
                recordAck(json);
                return;
            }
            if ("theme".equals(json.optString("m"))) {
                ThemeRequest request = themeRequest;
                if (request != null && SystemClock.elapsedRealtime() < request.expires &&
                        ThemeLink.authenticReply(json, token, sessionId, request.seq, request.ts, request.command)) {
                    String applied = json.optString("applied");
                    if (ThemeLink.isLayout(applied)) State.themeLayout = applied;
                    boolean ok = "ok".equals(json.optString("result"));
                    String message = ok && ThemeLink.isLayout(applied) ? "车机已确认：" + ThemeLink.label(applied)
                            : (ok ? "等待仪表渲染器就绪" : "车机未应用主题：" + json.optString("result"));
                    if (request.startTest && ok && ThemeLink.isLayout(applied)) {
                        if (json.optInt("active") == 1) startDisplayTest(SystemClock.elapsedRealtime());
                        else message = "另一台手机正在提供灯态，请先暂停其转发";
                    }
                    finishTheme(message);
                }
                return;
            }
            if ("nav".equals(json.optString("m"))) {
                if (prefs.navLinkEnabled() && networkNavRevision == navRevision) {
                    int revision = networkNavRevision;
                    String requestSession = sessionId;
                    handler.post(() -> {
                        if (!running || revision != navRevision || !requestSession.equals(sessionId)
                                || !prefs.navLinkEnabled() || !NavSync.canDispatch()) return;
                        try {
                            Intent request = navSync.accept(json, token, requestSession, !State.relaying);
                            if (request != null) NavSync.dispatch(this, request);
                        } catch (Exception ignored) {
                        }
                    });
                }
                return;
            }
            if (!"ack".equals(json.optString("m"))) {
                return;
            }
            if (!token.equals(json.optString("tok"))) {
                return;
            }
            String ackSession = json.optString("session_id");
            if (("1.2".equals(json.optString("v")) || !ackSession.isEmpty())
                    && !sessionId.equals(ackSession)) return;
            if (networkNavRevision == navRevision && sessionId.equals(ackSession)) {
                navSync.acceptLink(json, token, sessionId);
            }
            if (State.displayTestRunning && json.has("test_selected")
                    && json.optInt("seq", -1) == lastTestSeq) {
                if (json.optBoolean("test_selected")) lastTestAckElapsed = SystemClock.elapsedRealtime();
                else stopDisplayTest("当前手机失去显示优先权，测试已停止");
            }
            if (heartbeatSeq == json.optInt("seq", -2) && heartbeatTimestamp == json.optLong("ts", -1)
                    && sessionId.equals(ackSession)) {
                legacyAck = SystemClock.elapsedRealtime();
                State.lastError = "";
            }
            recordAck(json);
        } catch (Exception ignored) {
        }
    }

    private void recordAck(JSONObject json) {
        State.acks++;
        State.lastAckMs = System.currentTimeMillis();
        long echo = json.optLong("ts", 0L);
        State.lastRttMs = (echo > 0 && echo <= State.lastAckMs)
                ? (int) (State.lastAckMs - echo) : -1;
        State.notifyChanged();
    }

    private void updateNotification() {
        String text = "已抓 " + State.captured + " · 已发 " + State.forwarded
                + " · 回执 " + State.ago(State.lastAckMs);
        Notifications.update(this, Notifications.ID_TX, Proto.CH_TX, "红绿灯桥 · " + State.connectionText, text);
    }

    private void logOther(Intent intent) {
        if (intent == null) {
            return;
        }
        Bundle extras = intent.getExtras();
        if (extras == null) {
            return;
        }
        Set<String> keys = extras.keySet();
        StringBuilder sb = new StringBuilder("其他广播 ");
        for (String key : keys) {
            sb.append(key).append('=').append(extras.get(key)).append(' ');
        }
        if (sb.length() < 400) {
            State.event(sb.toString());
        }
    }

    @Override
    public void onDestroy() {
        running = false;
        State.txRunning = false;
        State.manualRequested = false;
        State.connectionText = "连接服务已停止";
        if (registeredNetworkCallback) connectivity.unregisterNetworkCallback(wifiCallback);
        wakeNetwork();
        State.navLinkReceiptAt = 0;
        State.navLinkState = "off";
        State.themePending = false;
        State.themeLayout = "";
        State.themeMessage = "";
        if (State.displayTestRunning) State.displayTestMessage = "转发已停止，等待车机卡片自动撤下";
        State.displayTestRunning = false;
        try {
            if (amapReceiver != null) {
                unregisterReceiver(amapReceiver);
            }
        } catch (Exception ignored) {
        }
        if (netThread != null) {
            netThread.interrupt();
            netThread = null;
        }
        closeSocket();
        if (wakeLock != null && wakeLock.isHeld()) {
            wakeLock.release();
        }
        State.event("手机端已停止");
        stopForeground(STOP_FOREGROUND_REMOVE);
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
