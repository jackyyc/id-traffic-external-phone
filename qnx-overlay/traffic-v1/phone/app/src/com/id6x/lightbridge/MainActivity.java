package com.id6x.lightbridge;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.text.InputType;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.AdapterView;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.RadioButton;
import android.widget.RadioGroup;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

/** 手机桥的连接、转发和仪表配置。 */
public final class MainActivity extends Activity implements State.Listener {

    private static final int REQ_NOTIFICATIONS = 101;
    static boolean resumed;

    private Prefs prefs;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private boolean building;

    private TextView statusDot;
    private TextView statusTitle;
    private TextView statusSub;
    private TextView targetLine;
    private TextView diagView;
    private Button txActionBtn;
    private Button testBtn;
    private Button themeBtn;
    private Button displayTestBtn;
    private TextView themeInfo;
    private TextView displayTestInfo;
    private TextView navLinkInfo;
    private LinearLayout senderBox;
    private EditText hostEdit;
    private EditText portEdit;
    private EditText tokenEdit;
    private Switch wakeSwitch;
    private Switch debugSwitch;
    private Spinner hostModeSpinner;

    private final Runnable refreshTick = new Runnable() {
        @Override
        public void run() {
            refresh();
            handler.postDelayed(this, 500);
        }
    };

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        setTheme(android.R.style.Theme_Material_NoActionBar);
        super.onCreate(savedInstanceState);
        prefs = new Prefs(this);
        getWindow().setStatusBarColor(Ui.BG);
        getWindow().setNavigationBarColor(Ui.BG);
        Notifications.ensureChannels(this);
        buildUi();
        startForegroundServiceSafely(new Intent(this, SenderService.class));
        maybeWelcome();
    }

    private String appVersion() {
        try {
            return getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (android.content.pm.PackageManager.NameNotFoundException e) {
            return "";
        }
    }

    private void maybeWelcome() {
        if (prefs.seenWelcome()) {
            return;
        }
        prefs.setSeenWelcome();
        new AlertDialog.Builder(this)
                .setTitle("使用前提")
                .setMessage("连接车机热点并填入已配对的共享码。自动模式会等待原厂或 CarLife 引导；手动模式由你启动转发。")
                .setPositiveButton("知道了", null)
                .show();
    }

    // ------------------------------------------------------------------ UI

    private void buildUi() {
        building = true;
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(Ui.BG);
        scroll.setFillViewport(true);
        scroll.setClipToPadding(false);

        LinearLayout content = Ui.column(this);
        int pad = Ui.dp(this, 20);
        content.setPadding(pad, Ui.dp(this, 22), pad, Ui.dp(this, 32));
        scroll.addView(content, new ScrollView.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView title = Ui.text(this, "红绿灯桥", 27, Ui.TEXT, true);
        content.addView(title);
        TextView subtitle = Ui.text(this, "把高德的红绿灯读秒，从手机送到车机屏幕", 13, Ui.DIM, false);
        add(content, subtitle, 4);

        LinearLayout statusCard = Ui.card(this);
        LinearLayout statusRow = Ui.row(this);
        statusDot = Ui.text(this, "●", 15, Ui.FAINT, true);
        statusTitle = Ui.text(this, "未启动", 18, Ui.TEXT, true);
        statusTitle.setPadding(Ui.dp(this, 7), 0, 0, 0);
        statusRow.addView(statusDot);
        statusRow.addView(statusTitle);
        statusCard.addView(statusRow);

        statusSub = Ui.text(this, "", 12, Ui.DIM, false);
        statusSub.setLineSpacing(Ui.dp(this, 3), 1f);
        add(statusCard, statusSub, 8);

        targetLine = Ui.mono(this, "", 11, Ui.FAINT);
        add(statusCard, targetLine, 8);
        add(content, statusCard, 14);

        buildConnectionCard(content);
        buildSenderCard(content);
        buildToolsCard(content);

        TextView footer = Ui.text(this,
                "v" + appVersion() + " · UDP " + Proto.PORT_DEFAULT + " · 自用工具，不修改高德与车机固件",
                10, Ui.FAINT, false);
        footer.setGravity(Gravity.CENTER);
        add(content, footer, 20);

        setContentView(scroll);
        building = false;
        refresh();
    }

    private void buildConnectionCard(LinearLayout content) {
        LinearLayout card = Ui.card(this);
        card.addView(Ui.label(this, "连接参数（两端一致）"));

        portEdit = Ui.edit(this, "端口", InputType.TYPE_CLASS_NUMBER);
        portEdit.setText(String.valueOf(prefs.port()));
        tokenEdit = Ui.edit(this, "共享码", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        tokenEdit.setTransformationMethod(android.text.method.PasswordTransformationMethod.getInstance());
        tokenEdit.setText(prefs.token());

        LinearLayout row = Ui.row(this);
        row.addView(portEdit, Ui.weight(1));
        LinearLayout.LayoutParams tokenLp = Ui.weight(1);
        tokenLp.leftMargin = Ui.dp(this, 10);
        row.addView(tokenEdit, tokenLp);
        add(card, row, 10);

        TextView hint = Ui.text(this,
                "首次使用时，在中控生成共享码，再在这里输入并配对。已有配对可继续保存并检查连接。",
                10.5f, Ui.FAINT, false);
        add(card, hint, 6);
        Button pair = Ui.button(this, "配对车机", false);
        pair.setOnClickListener(v -> pairVehicle(pair));
        add(card, pair, 8);
        add(content, card, 14);
    }

    private void pairVehicle(Button button) {
        String code = tokenEdit.getText().toString().trim();
        if (!code.matches("[1-9][0-9]{5}")) {
            Toast.makeText(this, "请输入中控显示的六位共享码", Toast.LENGTH_SHORT).show();
            return;
        }
        button.setEnabled(false);
        new Thread(() -> {
            boolean saved;
            try {
                saved = Net.pair(getApplicationContext(), code);
            } catch (Exception ignored) {
                saved = false;
            }
            final boolean accepted = saved;
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                button.setEnabled(true);
                if (accepted) {
                    prefs.setToken(code);
                    tokenEdit.setText(code);
                }
                Toast.makeText(this, accepted ? "车机已收到配对，等待后端连接" : "配对未确认，请检查热点及中控配对窗口",
                        Toast.LENGTH_LONG).show();
            });
        }, "Id6xPair").start();
    }

    private void buildSenderCard(LinearLayout content) {
        senderBox = Ui.card(this);
        senderBox.addView(Ui.label(this, "手机端 · 抓取与转发"));

        String configured = prefs.host();
        final boolean manual = configured != null && !configured.isEmpty()
                && !"auto".equals(configured) && !"broadcast".equals(configured);

        hostModeSpinner = new Spinner(this);
        final String[] modes = {"车机热点默认地址", "手动 IP"};
        ArrayAdapter<String> modeAdapter = new ArrayAdapter<>(this,
                android.R.layout.simple_spinner_item, modes);
        modeAdapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
        hostModeSpinner.setAdapter(modeAdapter);
        hostModeSpinner.setSelection(manual ? 1 : 0);

        hostEdit = Ui.edit(this, "目标 IP", InputType.TYPE_CLASS_TEXT
                | InputType.TYPE_TEXT_VARIATION_URI);
        hostEdit.setText(manual ? configured : Net.VEHICLE_HOST);
        hostEdit.setEnabled(manual);
        hostEdit.setAlpha(manual ? 1f : 0.45f);
        add(senderBox, hostModeSpinner, 10);
        add(senderBox, hostEdit, 8);

        TextView hostHint = Ui.text(this,
                "网关 " + safe(Net.wifiGateway(this), "未连接")
                        + " · 本机 " + safe(Net.localIpv4(this), "—"),
                10.5f, Ui.FAINT, false);
        add(senderBox, hostHint, 6);

        hostModeSpinner.setOnItemSelectedListener(new AdapterView.OnItemSelectedListener() {
            @Override
            public void onItemSelected(AdapterView<?> parent, View view, int position, long id) {
                if (building) {
                    return;
                }
                boolean isManual = position == 1;
                hostEdit.setEnabled(isManual);
                hostEdit.setAlpha(isManual ? 1f : 0.45f);
                if (!isManual) hostEdit.setText(Net.VEHICLE_HOST);
            }

            @Override
            public void onNothingSelected(AdapterView<?> parent) {
            }
        });

        wakeSwitch = new Switch(this);
        wakeSwitch.setText("保持 CPU 唤醒（更稳，费电）");
        wakeSwitch.setTextColor(Ui.DIM);
        wakeSwitch.setTextSize(12.5f);
        wakeSwitch.setChecked(prefs.keepAwake());
        add(senderBox, wakeSwitch, 10);

        debugSwitch = new Switch(this);
        debugSwitch.setText("诊断：记录所有广播类型");
        debugSwitch.setTextColor(Ui.DIM);
        debugSwitch.setTextSize(12.5f);
        debugSwitch.setChecked(prefs.debugAll());
        add(senderBox, debugSwitch, 2);

        Button battery = Ui.button(this, "电池优化白名单（可选）", false);
        battery.setOnClickListener(v -> {
            try {
                startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                        Uri.parse("package:" + getPackageName())));
            } catch (Exception e) {
                Toast.makeText(this, "请到系统设置 → 电池 → 应用耗电管理里放开本应用",
                        Toast.LENGTH_LONG).show();
            }
        });
        add(senderBox, battery, 8);

        RadioGroup relayMode = new RadioGroup(this);
        relayMode.setOrientation(LinearLayout.HORIZONTAL);
        RadioButton manualRelay = new RadioButton(this);
        manualRelay.setId(View.generateViewId());
        manualRelay.setText("手动转发");
        manualRelay.setTextColor(Ui.TEXT);
        relayMode.addView(manualRelay);
        RadioButton autoRelay = new RadioButton(this);
        autoRelay.setId(View.generateViewId());
        autoRelay.setText("自动转发");
        autoRelay.setTextColor(Ui.TEXT);
        relayMode.addView(autoRelay);
        relayMode.check(prefs.autoRelay() ? autoRelay.getId() : manualRelay.getId());
        relayMode.setOnCheckedChangeListener((group, selected) -> {
            saveFields();
            prefs.setAutoRelay(selected == autoRelay.getId());
            sendSenderAction(SenderService.MODE_CHANGED, null);
            refresh();
        });
        add(senderBox, relayMode, 12);

        txActionBtn = Ui.button(this, "开始转发", true);
        txActionBtn.setOnClickListener(v -> {
            saveFields();
            if (!State.manualRequested) requestNotificationPermission();
            sendSenderAction(State.manualRequested ? SenderService.MANUAL_STOP
                    : SenderService.MANUAL_START, null);
            refresh();
        });
        add(senderBox, txActionBtn, 8);

        Switch navLink = new Switch(this);
        navLink.setText("是否联动车机导航");
        navLink.setTextColor(Ui.TEXT);
        navLink.setChecked(prefs.navLinkEnabled());
        navLink.setOnCheckedChangeListener((button, enabled) -> {
            prefs.setNavLinkEnabled(enabled);
            if (State.txRunning) sendSenderAction(NavSync.ACTION, null);
            refresh();
        });
        add(senderBox, navLink, 8);
        navLinkInfo = Ui.text(this, "", 12, Ui.DIM, false);
        add(senderBox, navLinkInfo, 4);

        testBtn = Ui.button(this, "保存配置并检查连接", false);
        testBtn.setOnClickListener(v -> {
            saveFields();
            requestNotificationPermission();
            sendSenderAction(SenderService.CHECK, null);
        });
        add(senderBox, testBtn, 8);

        themeBtn = Ui.button(this, "仪表主题", false);
        themeBtn.setOnClickListener(v -> chooseTheme());
        add(senderBox, themeBtn, 8);
        themeInfo = Ui.text(this, "", 12, Ui.DIM, false);
        add(senderBox, themeInfo, 4);

        displayTestBtn = Ui.button(this, "红灯 100 秒显示测试", false);
        displayTestBtn.setOnClickListener(v -> {
            if (State.displayTestRunning) {
                sendSenderAction(DisplayTest.STOP, null);
            } else {
                new AlertDialog.Builder(this).setTitle("仪表红灯显示测试")
                        .setMessage("请在车辆停稳时测试。发送红灯 100 秒至 0 秒，完成后自动撤下卡片。")
                        .setNegativeButton("取消", null)
                        .setPositiveButton("开始", (dialog, which) -> sendSenderAction(DisplayTest.START, null))
                        .show();
            }
        });
        add(senderBox, displayTestBtn, 8);
        displayTestInfo = Ui.text(this, "", 12, Ui.DIM, false);
        add(senderBox, displayTestInfo, 4);

        TextView note = Ui.text(this,
                "高德车机版需在前台导航。手机桥把红绿灯广播发到车机热点网关，由 AGL 接收。", 10.5f, Ui.FAINT, false);
        note.setLineSpacing(Ui.dp(this, 2), 1f);
        add(senderBox, note, 8);

        add(content, senderBox, 14);
    }

    private void chooseTheme() {
        String[] layouts = {"left", "center", "right", ThemeLink.GET};
        new AlertDialog.Builder(this).setTitle("仪表主题 · " + ThemeLink.label(State.themeLayout))
                .setItems(new String[]{"左侧", "中央", "右侧（宽版行车数据界面）", "读取当前主题"},
                        (dialog, which) -> sendSenderAction(ThemeLink.ACTION, layouts[which]))
                .setNegativeButton("取消", null)
                .show();
    }

    private void sendSenderAction(String action, String layout) {
        Intent intent = new Intent(this, SenderService.class).setAction(action);
        if (layout != null) intent.putExtra("layout", layout);
        startForegroundServiceSafely(intent);
    }

    private void buildToolsCard(LinearLayout content) {
        LinearLayout tools = Ui.card(this);
        tools.addView(Ui.label(this, "联调与诊断"));

        LinearLayout row = Ui.row(this);
        Button copy = Ui.button(this, "复制诊断", false);
        copy.setOnClickListener(v -> copyDiagnostics());
        Button clear = Ui.button(this, "清空日志", false);
        clear.setOnClickListener(v -> {
            State.clearEvents();
            refresh();
        });
        row.addView(copy, Ui.weight(1));
        LinearLayout.LayoutParams clearLp = Ui.weight(1);
        clearLp.leftMargin = Ui.dp(this, 10);
        row.addView(clear, clearLp);
        add(tools, row, 8);

        diagView = Ui.mono(this, "", 10, Ui.DIM);
        diagView.setLineSpacing(Ui.dp(this, 1.5f), 1f);
        diagView.setMinHeight(Ui.dp(this, 90));
        add(tools, diagView, 10);

        add(content, tools, 14);
    }

    private void saveFields() {
        if (portEdit != null) {
            prefs.setPort(parseInt(portEdit.getText().toString(), Proto.PORT_DEFAULT));
        }
        if (tokenEdit != null) {
            prefs.setToken(tokenEdit.getText().toString().trim());
        }
        if (hostModeSpinner != null) {
            boolean manual = hostModeSpinner.getSelectedItemPosition() == 1;
            prefs.setHost(manual ? hostEdit.getText().toString() : "auto");
        }
        if (wakeSwitch != null) {
            prefs.setKeepAwake(wakeSwitch.isChecked());
        }
        if (debugSwitch != null) {
            prefs.setDebugAll(debugSwitch.isChecked());
        }
    }

    private void copyDiagnostics() {
        StringBuilder sb = new StringBuilder();
        sb.append("host=").append(State.resolvedHost).append(':').append(prefs.port())
                .append(" mode=").append(prefs.autoRelay() ? "auto" : "manual")
                .append(" connected=").append(State.connected)
                .append(" relaying=").append(State.relaying)
                .append(" captured=").append(State.captured)
                .append(" sent=").append(State.forwarded)
                .append(" acks=").append(State.acks)
                .append(" rtt=").append(State.lastRttMs)
                .append('\n');
        for (String line : State.recentEvents(30)) {
            sb.append(line).append('\n');
        }
        ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
        if (cm != null) {
            cm.setPrimaryClip(ClipData.newPlainText("lightbridge", sb.toString()));
            Toast.makeText(this, "诊断信息已复制", Toast.LENGTH_SHORT).show();
        }
    }

    private void requestNotificationPermission() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, REQ_NOTIFICATIONS);
        }
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        refresh();
    }

    // ------------------------------------------------------------------ state

    @Override
    protected void onResume() {
        super.onResume();
        resumed = true;
        State.addListener(this);
        handler.post(refreshTick);
        refresh();
    }

    @Override
    protected void onPause() {
        resumed = false;
        super.onPause();
        State.removeListener(this);
        handler.removeCallbacks(refreshTick);
        if (!building) {
            saveFields();
        }
    }

    @Override
    protected void onDestroy() {
        State.removeListener(this);
        handler.removeCallbacksAndMessages(null);
        super.onDestroy();
    }

    @Override
    public void onStateChanged() {
        refresh();
    }

    private void refresh() {
        if (building || statusTitle == null) {
            return;
        }
        txActionBtn.setVisibility(prefs.autoRelay() ? View.GONE : View.VISIBLE);
        txActionBtn.setText(State.manualRequested ? "停止转发" : "开始转发");
        txActionBtn.setEnabled(State.txRunning);
        boolean toolsReady = State.connected || State.relaying;
        themeBtn.setEnabled(toolsReady && !State.themePending);
        themeInfo.setText(toolsReady ? State.themeMessage : "连接后可选择仪表主题");
        displayTestBtn.setEnabled(toolsReady && (!State.themePending || State.displayTestRunning));
        displayTestBtn.setText(State.displayTestRunning ? "停止红灯测试" : "红灯 100 秒显示测试");
        displayTestInfo.setText(State.displayTestMessage);
        if (navLinkInfo != null) {
            String state = State.navLinkState;
            String message = "联动关闭";
            if (State.txRunning && "stopping".equals(state)) message = "联动关闭 · 正在撤回路线保护";
            if (State.txRunning && "cleanup_error".equals(state)) message = "联动关闭 · 路线保护撤回异常";
            if (prefs.navLinkEnabled()) {
                if (!State.relaying) message = "联动已授权 · 等待转发";
                else if (State.navLinkReceiptAt == 0 || android.os.SystemClock.elapsedRealtime() - State.navLinkReceiptAt >= 6000) {
                    message = "等待车机回执";
                } else {
                    switch (state) {
                        case "ready": message = "联动已开启 · 原厂路线保护就绪"; break;
                        case "standby": message = "联动已开启 · 路线保护待命"; break;
                        case "not_selected": message = "当前由另一台手机负责联动"; break;
                        case "error": message = "路线保护异常 · CarLife 联动等待"; break;
                        case "off": message = "车机联动未启用"; break;
                        default: message = "等待 CarLife 状态或路线保护";
                    }
                }
            }
            navLinkInfo.setText(message);
        }

        statusDot.setTextColor(State.connected ? Ui.GOOD : (State.txRunning ? Ui.WARN : Ui.FAINT));
        statusTitle.setText(State.connectionText);
        StringBuilder sub = new StringBuilder("高德广播 ").append(State.ago(State.lastCaptureMs))
                .append(" · 已抓 ").append(State.captured).append(" 条 · 已发 ").append(State.forwarded).append(" 条");
        if (State.connected) {
            sub.append('\n').append("车机回执 ").append(State.ago(State.lastAckMs))
                    .append(" · RTT ").append(State.lastRttMs).append(" ms");
        }
        if (!TextUtils.isEmpty(State.lastError)) sub.append('\n').append(State.lastError);
        statusSub.setText(sub.toString());
        targetLine.setText(safe(State.resolvedHost, Net.VEHICLE_HOST) + ":" + prefs.port());
        StringBuilder log = new StringBuilder();
        for (String line : State.recentEvents(15)) {
            if (log.length() > 0) log.append('\n');
            log.append(line);
        }
        diagView.setText(log);
    }

    private void startForegroundServiceSafely(Intent intent) {
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                startForegroundService(intent);
            } else {
                startService(intent);
            }
        } catch (Exception e) {
            State.event("启动前台服务失败: " + e);
            Toast.makeText(this, "启动失败：" + e, Toast.LENGTH_LONG).show();
        }
    }

    private void add(LinearLayout parent, View child, int topDp) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin = Ui.dp(this, topDp);
        parent.addView(child, lp);
    }

    private static int parseInt(String text, int fallback) {
        try {
            int value = Integer.parseInt(text.trim());
            return value > 0 ? value : fallback;
        } catch (Exception e) {
            return fallback;
        }
    }

    private static String safe(String value, String fallback) {
        return TextUtils.isEmpty(value) ? fallback : value;
    }
}
