package com.id6x.lightbridge;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

public final class VehicleActivity extends Activity {
    private final Handler handler = new Handler(Looper.getMainLooper());
    private TextView status;
    private Button displayTest;
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            status.setText(VehicleSender.status());
            displayTest.setText(VehicleSender.displayTestRunning() ? "停止红灯测试" : "红灯 100 秒显示测试");
            displayTest.setEnabled(VehicleSender.displayTestAvailable());
            handler.postDelayed(this, 1000);
        }
    };

    static SharedPreferences settings(Context context) {
        return context.getSharedPreferences("vehicle-bridge", Context.MODE_PRIVATE);
    }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        SharedPreferences settings = settings(this);
        ScrollView scroll = new ScrollView(this);
        LinearLayout content = new LinearLayout(this);
        content.setOrientation(LinearLayout.VERTICAL);
        int pad = Math.round(20 * getResources().getDisplayMetrics().density);
        content.setPadding(pad, pad, pad, pad);
        scroll.addView(content);
        setContentView(scroll);

        TextView title = new TextView(this);
        title.setText("车机红绿灯桥");
        title.setTextSize(23);
        content.addView(title);
        status = new TextView(this);
        status.setPadding(0, pad / 2, 0, pad / 2);
        content.addView(status);
        EditText token = new EditText(this);
        token.setSingleLine(true);
        token.setHint("车机桥配对密钥");
        token.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        token.setText(settings.getString("token", ""));
        content.addView(token);
        CheckBox navigation = option(content, "联动原厂导航到高德", settings.getBoolean("navigation", false));
        CheckBox openAmap = option(content, "联动时在中控前台打开高德",
                settings.getBoolean("showAmapInForeground", false));
        CheckBox boot = option(content, "随车机安卓启动", settings.getBoolean("boot", true));
        openAmap.setEnabled(navigation.isChecked());
        navigation.setOnCheckedChangeListener((button, enabled) -> openAmap.setEnabled(enabled));
        Button start = new Button(this);
        start.setText("保存并启动");
        start.setOnClickListener(view -> {
            String code = token.getText().toString().trim();
            if (!VehicleSender.validToken(code)) {
                token.setError("请输入 32 位十六进制密钥");
                return;
            }
            settings.edit().putString("token", code).putBoolean("enabled", true)
                    .putBoolean("navigation", navigation.isChecked())
                    .putBoolean("showAmapInForeground", openAmap.isChecked())
                    .putBoolean("boot", boot.isChecked()).apply();
            startForegroundService(new Intent(this, VehicleSender.class));
        });
        content.addView(start);
        Button stop = new Button(this);
        stop.setText("停止");
        stop.setOnClickListener(view -> {
            settings.edit().putBoolean("enabled", false).apply();
            stopService(new Intent(this, VehicleSender.class));
        });
        content.addView(stop);
        displayTest = new Button(this);
        displayTest.setText("红灯 100 秒显示测试");
        displayTest.setEnabled(false);
        displayTest.setOnClickListener(view -> {
            if (VehicleSender.displayTestRunning()) {
                startForegroundService(new Intent(this, VehicleSender.class).setAction(DisplayTest.STOP));
                return;
            }
            new AlertDialog.Builder(this)
                    .setMessage("请驻车后开始。测试期间仪表和 HUD 会显示模拟红灯倒计时。")
                    .setNegativeButton("取消", null)
                    .setPositiveButton("开始", (dialog, which) ->
                            startForegroundService(new Intent(this, VehicleSender.class).setAction(DisplayTest.START)))
                    .show();
        });
        content.addView(displayTest);
    }

    private CheckBox option(LinearLayout content, String title, boolean enabled) {
        CheckBox box = new CheckBox(this);
        box.setText(title);
        box.setChecked(enabled);
        content.addView(box);
        return box;
    }

    @Override protected void onStart() {
        super.onStart();
        handler.post(refresh);
    }

    @Override protected void onStop() {
        handler.removeCallbacks(refresh);
        super.onStop();
    }
}
