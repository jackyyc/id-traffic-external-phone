package com.id6x.lightbridge;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicReference;

import org.json.JSONObject;

public final class VehicleSender extends Service {
    private static final String TAG = "VehicleLightBridge";
    private static final String CHANNEL = "vehicle_light_relay";
    private static final int PORT = 47802;
    private static final int MAX_REPLY_BYTES = 4096;
    private static final long MAX_AGE_MS = 5000;
    private static final long PING_MS = 2000;
    private static volatile String connection = "未运行";
    private static volatile long captured;
    private static volatile long sent;
    private static volatile long acknowledged;
    private static volatile boolean testSupported;
    private static volatile boolean testRunning;
    private static volatile String testMessage = "";

    private final AtomicReference<Tl> latest = new AtomicReference<>();
    private final AtomicReference<Tl> withdrawal = new AtomicReference<>();
    private final AtomicReference<String> testCommand = new AtomicReference<>();
    private final Handler main = new Handler(Looper.getMainLooper());
    private final NavSync navSync = new NavSync();
    private volatile Socket socket;
    private volatile boolean running;
    private volatile String activeNavigationSession;
    private SharedPreferences settings;
    private Thread worker;
    private boolean navEnabled;
    private VehicleGuide vehicleGuide;

    private final BroadcastReceiver receiver = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) {
            Tl signal = Tl.fromBroadcast(intent, false);
            if (signal == null) return;
            if (++captured == 1) Log.i(TAG, "First AMap 60073 broadcast received");
            if (signal.status == -1) {
                latest.set(null);
                withdrawal.set(signal);
            } else {
                latest.set(signal);
            }
        }
    };

    static boolean validToken(String code) {
        return code.matches("[0-9a-f]{32}");
    }

    static String status() {
        String hint = testMessage;
        if (hint.isEmpty() && "已连接 AGL".equals(connection) && !testSupported) {
            hint = "红灯测试需要更新 AGL 接收器";
        }
        return connection + "\n已收灯态 " + captured + " · 已发灯态 " + sent + " · AGL 回执 " + acknowledged
                + (hint.isEmpty() ? "" : "\n" + hint);
    }

    static boolean displayTestAvailable() { return testSupported; }

    static boolean displayTestRunning() { return testRunning; }

    @Override public void onCreate() {
        super.onCreate();
        settings = VehicleActivity.settings(this);
        vehicleGuide = new VehicleGuide(this, main);
        NotificationManager notifications = getSystemService(NotificationManager.class);
        notifications.createNotificationChannel(new NotificationChannel(CHANNEL, "车机红绿灯桥", NotificationManager.IMPORTANCE_LOW));
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, VehicleActivity.class),
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        startForeground(1, new Notification.Builder(this, CHANNEL).setOngoing(true)
                .setSmallIcon(R.drawable.ic_stat).setContentTitle("车机红绿灯桥")
                .setContentText("监听车机高德灯态").setContentIntent(open).build());
        registerReceiver(receiver, new IntentFilter(Proto.ACTION_AMAP));
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (!settings.getBoolean("enabled", false) || !validToken(settings.getString("token", ""))) {
            stopSelf();
            return START_NOT_STICKY;
        }
        if (worker == null) {
            running = true;
            navEnabled = settings.getBoolean("navigation", false);
            navSync.configure(navEnabled);
            worker = new Thread(this::run, "vehicle-light-tcp");
            worker.start();
        }
        String action = intent == null ? null : intent.getAction();
        if (DisplayTest.START.equals(action) || DisplayTest.STOP.equals(action)) {
            if (testSupported) testCommand.set(action);
        }
        return START_STICKY;
    }

    private void run() {
        int delay = 1000;
        while (running) {
            updateConnection("等待 AGL 本机入口");
            String token = settings.getString("token", "");
            try (Socket connection = new Socket()) {
                socket = connection;
                if (!running) return;
                connection.connect(new InetSocketAddress("127.0.0.1", PORT), 1500);
                connection.setSoTimeout(1500);
                connection.setTcpNoDelay(true);
                try {
                    relay(connection, token);
                    delay = 1000;
                } finally {
                    activeNavigationSession = null;
                    main.post(vehicleGuide::discardPending);
                    finishTestSession();
                }
            } catch (Exception failure) {
                if (!running) return;
                if ("已连接 AGL".equals(connection)) delay = 1000;
                updateConnection("AGL 回执中断，正在重连");
                try {
                    Thread.sleep(delay);
                } catch (InterruptedException stopped) {
                    return;
                }
                delay = Math.min(delay * 2, 8000);
            } finally {
                socket = null;
            }
        }
    }

    private void relay(Socket connection, String token) throws Exception {
        String session = UUID.randomUUID().toString().replace("-", "");
        DisplayTest displayTest = new DisplayTest();
        navSync.reconnect();
        activeNavigationSession = session;
        int seq = 0;
        long nextPing = 0;
        while (running && token.equals(settings.getString("token", ""))) {
            boolean preference = settings.getBoolean("navigation", false);
            if (preference != navEnabled) {
                navEnabled = preference;
                navSync.configure(navEnabled);
                main.post(vehicleGuide::discardPending);
                nextPing = 0;
            }
            long now = SystemClock.elapsedRealtime();
            String action = testCommand.getAndSet(null);
            if (DisplayTest.START.equals(action) && !displayTest.active()) {
                displayTest.start(now);
                testRunning = true;
                testMessage = "正在确认车辆静止…";
            }
            boolean testPacket = displayTest.active();
            Tl signal;
            if (testPacket) {
                // Samples collected during the test must not reappear on exit.
                latest.set(null);
                withdrawal.set(null);
                int seconds;
                if (DisplayTest.STOP.equals(action)) {
                    displayTest.stop();
                    seconds = DisplayTest.WITHDRAW;
                } else {
                    seconds = displayTest.step(now);
                }
                if (seconds == DisplayTest.NONE) {
                    Thread.sleep(100);
                    continue;
                }
                signal = new Tl();
                signal.status = seconds < 0 ? -1 : 1;
                signal.red = seconds;
                signal.capturedElapsed = now;
            } else {
                signal = withdrawal.getAndSet(null);
                if (signal == null) signal = latest.getAndSet(null);
            }
            long age = signal == null ? MAX_AGE_MS : now - signal.capturedElapsed;
            if (age < 0 || age >= MAX_AGE_MS) signal = null;
            if (signal == null && now < nextPing) {
                Thread.sleep(150);
                continue;
            }
            ++seq;
            JSONObject packet = signal == null ? Proto.heartbeat(token, seq, session)
                    : signal.toJson(token, seq, session, age);
            if (testPacket) packet.put("test", true);
            // The alternate source may expose a dedicated green countdown.
            if (signal != null && signal.status == 4 && signal.red < 0 && signal.green >= 0) {
                packet.put("red", signal.green);
            }
            if (navEnabled) navSync.addRequest(packet, seq, token);
            connection.getOutputStream().write((packet + "\n").getBytes(StandardCharsets.UTF_8));
            JSONObject receipt = receive(connection.getInputStream());
            if (!"ack".equals(receipt.optString("m")) || !session.equals(receipt.optString("session_id"))
                    || seq != receipt.optInt("seq") || packet.getLong("ts") != receipt.optLong("ts")) {
                throw new IOException("Invalid AGL receipt");
            }
            testSupported = receipt.optBoolean("test_supported", false);
            if (testPacket) {
                if (!testSupported || !receipt.optBoolean("test_selected", false)) {
                    displayTest.stop();
                    testRunning = false;
                    testMessage = "红灯测试已撤下，请确认车辆静止";
                } else if (signal.red < 0) {
                    testRunning = false;
                    testMessage = DisplayTest.STOP.equals(action) ? "测试已停止，卡片已撤下" : "测试完成，卡片已撤下";
                } else {
                    testMessage = "红灯测试 " + signal.red + " 秒";
                }
            }
            navSync.acceptLink(receipt, token, session);
            acknowledged++;
            if (signal != null) sent++;
            updateConnection("已连接 AGL");
            if (receipt.has("navigation")) {
                Intent request = navSync.accept(receipt.getJSONObject("navigation"), token, session, false, true);
                if (request != null) main.post(() -> {
                    boolean foreground = settings.getBoolean("showAmapInForeground", false);
                    vehicleGuide.submit(request, foreground, () ->
                            running && session.equals(activeNavigationSession)
                            && settings.getBoolean("navigation", false)
                            && settings.getBoolean("showAmapInForeground", false) == foreground
                            && NavSync.canDispatch());
                });
            }
            nextPing = now + PING_MS;
        }
    }

    private void finishTestSession() {
        testSupported = false;
        testCommand.set(null);
        if (testRunning) testMessage = "连接结束，测试已停止";
        testRunning = false;
    }

    private static JSONObject receive(InputStream input) throws Exception {
        ByteArrayOutputStream line = new ByteArrayOutputStream();
        while (line.size() <= MAX_REPLY_BYTES) {
            int value = input.read();
            if (value < 0) throw new IOException("AGL closed the connection");
            if (value == '\n') return new JSONObject(line.toString("UTF-8"));
            line.write(value);
        }
        throw new IOException("AGL receipt too large");
    }

    private static void updateConnection(String value) {
        if (!connection.equals(value)) {
            connection = value;
            Log.i(TAG, value);
        }
    }

    @Override public void onDestroy() {
        running = false;
        activeNavigationSession = null;
        vehicleGuide.discardPending();
        unregisterReceiver(receiver);
        Socket previous = socket;
        if (previous != null) try { previous.close(); } catch (IOException ignored) { }
        if (worker != null) worker.interrupt();
        finishTestSession();
        main.removeCallbacksAndMessages(null);
        updateConnection("未运行");
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
