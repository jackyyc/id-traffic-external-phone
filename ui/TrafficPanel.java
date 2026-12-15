package id6x.aglhmitest;

import de.vw.mib.graphics.Color;
import de.vw.mib.widgets.TextArea;
import de.vw.mib.widgets.models.WidgetModel;
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.ScheduledThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

final class TrafficPanel {
    static final boolean ENABLED = TrafficPanel.class.getResource("traffic-ui") != null;
    private static final String CONTROL = "/data/id6x-traffic-v1/control.sh";
    private static final Color CARD = TestPage.color(24, 35, 52);
    private static final Color SECONDARY = TestPage.color(188, 205, 222);
    private static final Color BLUE = TestPage.color(119, 209, 255);
    private static final Pattern PREFERENCES = Pattern.compile(
            "PREFERENCES (left|center|right) (start|live) (on|off) (on|off)");
    private static final Pattern IMAGE = Pattern.compile("\"Image\":(\\d+)[,}]");
    private static final Pattern APPLIED = Pattern.compile("\"Applied\":(-?\\d+)");

    private static final Pattern BOOT = Pattern.compile(
            "AUTOSTART (new|off|on|blocked|unknown) (idle|queued|waiting|ready|failed)"
            + " (enable|disable|none) ([-a-z]+) (-|[a-f0-9]{16}) (idle|pending|saved|failed) ([-a-z]+)");
    private final ScheduledThreadPoolExecutor worker = new ScheduledThreadPoolExecutor(1, task -> {
        Thread thread = new Thread(task, "Id6xTrafficSettings");
        thread.setDaemon(true);
        return thread;
    });
    private final AtomicBoolean updateQueued = new AtomicBoolean();
    private final TextArea phone;
    private final TextArea signal;
    private final TextArea display;
    private final TextArea boot;
    private final TextArea pairButton;
    private final TextArea layout;
    private final TextArea follow;
    private final TextArea nav;
    private final TextArea voice;
    private final TextArea bootToggle;
    private final TextArea feedback;
    private Snapshot current;
    private boolean changing;
    private boolean closed;
    private String bootRequest = "";
    private String bootAction = "";
    private long bootDeadline;
    private String pairCode = "";

    TrafficPanel(List<WidgetModel> widgets, Runnable exitPressed, Runnable exit) {
        label(widgets, "TrafficTitle", "红绿灯", 42, 27, 650, 72, 49, TestPage.WHITE);
        TestPage.button(widgets, "TrafficExit", "回主页", 1161, 31, 162, 64, exitPressed, exit);
        widgets.add(TestPage.fill("TrafficStatusCard", 42, 127, 399, 508, CARD));
        widgets.add(TestPage.fill("TrafficSettingsCard", 463, 127, 860, 508, CARD));
        label(widgets, "TrafficStatusTitle", "运行状态", 70, 149, 345, 54, 31, TestPage.WHITE);
        label(widgets, "TrafficSettingsTitle", "仪表与提醒", 491, 149, 780, 54, 31, TestPage.WHITE);
        phone = value(widgets, "TrafficPhone", "手机桥 · 检查中", 70, 230, 345);
        signal = value(widgets, "TrafficSignal", "灯态 · 检查中", 70, 318, 345);
        display = value(widgets, "TrafficDisplay", "仪表 · 检查中", 70, 406, 345);
        boot = value(widgets, "TrafficBootState", "自启 · 检查中", 70, 494, 345);
        pairButton = TestPage.button(widgets, "TrafficPair", "手机配对", 70, 563, 345, 51, this::pairPhone);

        layout = value(widgets, "TrafficLayout", "仪表位置", 491, 215, 280);
        TestPage.button(widgets, "TrafficLeft", "左侧", 783, 215, 158, 58,
                () -> change("theme", "set", "left"));
        TestPage.button(widgets, "TrafficCenter", "中央", 951, 215, 158, 58,
                () -> change("theme", "set", "center"));
        TestPage.button(widgets, "TrafficRight", "右侧", 1119, 215, 158, 58,
                () -> change("theme", "set", "right"));
        follow = value(widgets, "TrafficFollow", "日夜配色", 491, 294, 280);
        TestPage.button(widgets, "TrafficStart", "导航开始时", 783, 294, 242, 58,
                () -> change("theme", "follow", "start"));
        TestPage.button(widgets, "TrafficLive", "实时跟随", 1035, 294, 242, 58,
                () -> change("theme", "follow", "live"));
        value(widgets, "TrafficNavLabel", "原厂导航联动", 491, 377, 550);
        nav = TestPage.button(widgets, "TrafficNav", "读取中", 1097, 377, 180, 58,
                () -> toggle(true));
        value(widgets, "TrafficVoiceLabel", "语音提示", 491, 456, 550);
        voice = TestPage.button(widgets, "TrafficVoice", "读取中", 1097, 456, 180, 58,
                () -> toggle(false));
        value(widgets, "TrafficBootLabel", "开机自启", 491, 534, 550);
        bootToggle = TestPage.button(widgets, "TrafficBootToggle", "读取中", 1097, 534, 180, 58,
                this::toggleBoot);
        label(widgets, "TrafficApplyNote", "联动与语音设置在红绿灯服务下次启动时生效",
                491, 597, 795, 34, 23, SECONDARY);
        feedback = label(widgets, "TrafficFeedback", "", 44, 640, 1277, 48, 25, BLUE);
    }

    private static TextArea value(List<WidgetModel> widgets, String name, String text,
            int x, int y, int width) {
        return label(widgets, name, text, x, y, width, 58, 25, TestPage.WHITE);
    }

    private static TextArea label(List<WidgetModel> widgets, String name, String text,
            int x, int y, int width, int height, int size, Color color) {
        TextArea widget = TestPage.label(name, text, x, y, width, height, size, color);
        widgets.add(widget);
        return widget;
    }

    void start() {
        worker.scheduleWithFixedDelay(() -> {
            if (!updateQueued.compareAndSet(false, true)) {
                return;
            }
            Snapshot next = readSnapshot();
            dispatch(() -> {
                updateQueued.set(false);
                if (!changing) {
                    render(next);
                }
            });
        }, 0, 2, TimeUnit.SECONDS);
    }

    void close() {
        closed = true;
        // A submitted settings transaction may be waiting for renderer confirmation or rollback.
        worker.shutdown();
    }

    private void dispatch(Runnable action) {
        try {
            HmiTest.dispatch(() -> {
                if (!closed) {
                    action.run();
                }
            });
        } catch (RuntimeException | LinkageError failure) {
            updateQueued.set(false);
            HmiTest.log("TRAFFIC_UI_DISPATCH_ERROR");
        }
    }

    private void toggle(boolean navigation) {
        if (current != null) {
            boolean enabled = navigation ? current.nav : current.voice;
            change("feature", navigation ? "nav" : "voice", enabled ? "off" : "on");
        }
    }

    private void pairPhone() {
        if (changing || closed || current == null || current.pair.startsWith("PAIRING legacy")) return;
        boolean cancel = current.pair.startsWith("PAIRING open ") || current.pair.startsWith("PAIRING waiting ");
        if (current.pair.startsWith("PAIRING applying ") || (!cancel && current.pair.endsWith(" 2"))) return;
        changing = true;
        worker.execute(() -> {
            String response = "";
            try {
                response = call("pair", cancel ? "cancel" : "start")[0];
            } catch (IOException failure) {
                HmiTest.log("TRAFFIC_UI_PAIR_NOT_CONFIRMED");
            }
            final String receipt = response;
            Snapshot next = readSnapshot();
            dispatch(() -> {
                pairCode = receipt.matches("PAIR_CODE [1-9][0-9]{5}") ? receipt.substring(10) : "";
                changing = false;
                render(next);
                if (!pairCode.isEmpty()) {
                    feedback.set_text("共享码 " + pairCode + " · 请在手机桥配对（3 分钟内）");
                } else {
                    feedback.set_text("PAIR_CLOSED".equals(receipt) ? "配对已关闭" : "配对未启动，请检查热点与后端状态");
                }
            });
        });
    }

    private void toggleBoot() {
        if (changing || closed || !bootRequest.isEmpty() || current == null || current.boot == null) {
            return;
        }
        BootStatus status = current.boot;
        if ("none".equals(status.action)) {
            feedback.set_text(bootReason(status.reason));
            return;
        }
        changing = true;
        bootToggle.set_text("设置中…");
        feedback.set_text("正在提交自启设置…");
        worker.execute(() -> {
            String id = "";
            String message = "自启设置未确认，请刷新后重试";
            try {
                String response = call("autostart", status.action)[0];
                if (response.matches("BOOT_QUEUED [a-f0-9]{16}")) {
                    id = response.substring("BOOT_QUEUED ".length());
                } else if (response.startsWith("BOOT_NOT_APPLIED ")) {
                    message = bootReason(response.substring("BOOT_NOT_APPLIED ".length()));
                }
            } catch (IOException e) {
                HmiTest.log("TRAFFIC_UI_AUTOSTART_UNCONFIRMED");
            }
            Snapshot next = readSnapshot();
            final String submitted = id;
            final String result = message;
            dispatch(() -> {
                bootRequest = submitted;
                bootAction = status.action;
                bootDeadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(48);
                changing = false;
                feedback.set_text(submitted.isEmpty() ? result : "正在核对自启设置…");
                render(next);
            });
        });
    }

    private void change(String category, String key, String value) {
        if (changing || closed || current == null) {
            return;
        }
        changing = true;
        feedback.set_text("正在保存…");
        worker.execute(() -> {
            String message = "设置未确认，请查看当前状态后重试";
            try {
                String receipt = call(category, key, value)[0];
                if (receipt.startsWith("THEME_APPLIED ")) {
                    message = "仪表设置已应用";
                } else if (receipt.startsWith("FEATURE_SAVED ") || receipt.startsWith("THEME_SAVED ")) {
                    message = "已保存，下次启动红绿灯服务时生效";
                }
            } catch (IOException failure) {
                HmiTest.log("TRAFFIC_UI_SETTING_UNCONFIRMED");
            }
            String result = message;
            Snapshot next = readSnapshot();
            dispatch(() -> {
                changing = false;
                render(next);
                feedback.set_text(result);
            });
        });
    }

    private void render(Snapshot next) {
        current = next;
        if (next == null) {
            phone.set_text("服务接口不可用");
            signal.set_text("灯态 · 未知");
            display.set_text("仪表 · 未知");
            layout.set_text("仪表位置");
            follow.set_text("日夜配色");
            nav.set_text("不可用");
            voice.set_text("不可用");
            pairButton.set_text("手机配对 · 不可用");
            renderBoot(null);
            return;
        }
        String json = next.status;
        boolean linked = json.contains("\"Link\":true");
        boolean fresh = json.contains("\"InputFresh\":true");
        boolean renderer = json.contains("\"Renderer\":true");
        Matcher applied = APPLIED.matcher(json);
        String frame = applied.find() ? applied.group(1) : "";
        phone.set_text(json.isEmpty() ? "红绿灯服务未运行"
                : "{}".equals(json) ? "手机桥 · 等待状态"
                : json.contains("\"Pairing\":\"UNPAIRED\"") ? "手机桥 · 未配对"
                : !linked && json.contains("\"Pairing\":\"PAIRED\"") ? "手机桥 · 已配对，待连接"
                : linked ? "手机桥 · 已连接" : "手机桥 · 未连接");
        signal.set_text(fresh && IMAGE.matcher(json).find() ? "灯态 · 有效" : "灯态 · 暂无灯态");
        display.set_text(!renderer || frame.isEmpty() || "-2".equals(frame) ? "仪表 · 未确认"
                : "-1".equals(frame) ? "仪表 · 已隐藏" : "仪表 · 已显示");
        String position = "left".equals(next.layout) ? "左侧" : "center".equals(next.layout) ? "中央" : "右侧";
        layout.set_text("仪表位置 · " + position);
        follow.set_text("日夜配色 · " + ("live".equals(next.follow) ? "实时" : "开始时"));
        nav.set_text(next.nav ? "已开启" : "已关闭");
        voice.set_text(next.voice ? "已开启" : "已关闭");
        renderBoot(next.boot);
        boolean open = next.pair.startsWith("PAIRING open ") || next.pair.startsWith("PAIRING waiting ");
        String button = open ? "关闭配对" : next.pair.startsWith("PAIRING applying ") ? "生效中…"
                : next.pair.startsWith("PAIRING legacy") ? "沿用原配对" : next.pair.endsWith(" 2") ? "已配对 2 台"
                : next.pair.endsWith(" 1") ? "添加手机" : "生成共享码";
        pairButton.set_text(button);
        if (!open && !pairCode.isEmpty()) {
            pairCode = "";
            feedback.set_text(next.pair.startsWith("PAIRING paired ") ? "配对已生效"
                    : next.pair.startsWith("PAIRING applying ") ? "配对正在生效" : "配对窗口已关闭");
        }
    }

    private void renderBoot(BootStatus status) {
        if (!bootRequest.isEmpty()) {
            if (status != null && bootRequest.equals(status.request) && "saved".equals(status.result)) {
                bootRequest = "";
                if ("disable".equals(bootAction)) {
                    feedback.set_text("已关闭自启，本次运行状态保留");
                } else {
                    feedback.set_text("on".equals(status.state) ? "已开启自启，下次开机生效"
                            : "设置已保存，启动状态待确认");
                }
            } else if (status != null && bootRequest.equals(status.request) && "failed".equals(status.result)) {
                bootRequest = "";
                feedback.set_text(bootReason(status.detail));
            } else if (System.nanoTime() >= bootDeadline) {
                bootRequest = "";
                feedback.set_text("自启设置未确认，请核对当前状态");
            }
        }
        if (status == null) {
            boot.set_text("自启 · 状态未知");
            bootToggle.set_text(bootRequest.isEmpty() ? "不可用" : "设置中…");
            return;
        }
        String message;
        switch (status.state) {
        case "on":
            switch (status.outcome) {
            case "queued": message = "已提交启动"; break;
            case "waiting": message = "等待启动依赖"; break;
            case "ready": message = "已开启，本次已启动"; break;
            case "failed": message = "已开启，本次启动失败"; break;
            default: message = "已开启";
            }
            break;
        case "off": message = "已关闭"; break;
        case "new": message = "未接入"; break;
        case "blocked": message = "启动权限或配置待核对"; break;
        default: message = "状态未知";
        }
        boot.set_text("自启 · " + message);
        String button = "不可用";
        if ("enable".equals(status.action)) button = "开启";
        if ("disable".equals(status.action)) button = "on".equals(status.state) ? "关闭" : "关闭旧配置";
        bootToggle.set_text(bootRequest.isEmpty() ? button : "设置中…");
    }

    private static String bootReason(String reason) {
        switch (reason) {
        case "authority": return "启动权限未验证，请检查受信启动入口";
        case "shared": return "现有共享钩子不受支持，请先核对车机启动链";
        case "recovery": return "请先通过维护入口确认本地恢复方式";
        case "conflict": return "自启配置与文件不一致，请检查启动链";
        case "rollback": return "自启写入失败，回滚待确认";
        case "busy": return "有设置正在处理，请稍后再试";
        default: return "自启设置未完成，请核对当前状态";
        }
    }

    private static Snapshot readSnapshot() {
        try {
            String[] lines = call("ui-status");
            Matcher prefs = PREFERENCES.matcher(lines[0]);
            Matcher boot = BOOT.matcher(lines[2]);
            return prefs.matches() ? new Snapshot(prefs, lines[1], boot.matches() ? new BootStatus(boot) : null, lines[3]) : null;
        } catch (IOException failure) {
            return null;
        }
    }

    private static String[] call(String... arguments) throws IOException {
        List<String> command = new ArrayList<>(Arrays.asList("/bin/sh", CONTROL));
        command.addAll(Arrays.asList(arguments));
        Process process = new ProcessBuilder(command)
                .redirectError(ProcessBuilder.Redirect.to(new java.io.File("/dev/null"))).start();
        try (BufferedReader output = new BufferedReader(
                new InputStreamReader(process.getInputStream(), StandardCharsets.UTF_8))) {
            process.getOutputStream().close();
            if (!process.waitFor(9, TimeUnit.SECONDS)) {
                throw new IOException("Traffic control unavailable");
            }
            String receipt = output.readLine();
            if (process.exitValue() != 0 && !("autostart".equals(arguments[0])
                    && receipt != null && receipt.matches("BOOT_NOT_APPLIED [a-z]+"))) {
                throw new IOException("Traffic control unavailable");
            }
            String state = "ui-status".equals(arguments[0]) ? output.readLine() : null;
            String boot = "ui-status".equals(arguments[0]) ? output.readLine() : null;
            String pair = "ui-status".equals(arguments[0]) ? output.readLine() : null;
            return new String[] {receipt == null ? "" : receipt, state == null ? "" : state, boot == null ? "" : boot,
                    pair == null ? "PAIRING legacy 0" : pair};
        } catch (InterruptedException failure) {
            Thread.currentThread().interrupt();
            throw new IOException(failure);
        } finally {
            if (process.isAlive()) {
                process.destroyForcibly();
            }
        }
    }

    private static final class Snapshot {
        final String layout;
        final String follow;
        final boolean nav;
        final boolean voice;
        final String status;
        final BootStatus boot;
        final String pair;

        Snapshot(Matcher prefs, String status, BootStatus boot, String pair) {
            layout = prefs.group(1);
            follow = prefs.group(2);
            nav = "on".equals(prefs.group(3));
            voice = "on".equals(prefs.group(4));
            this.status = status;
            this.boot = boot;
            this.pair = pair;
        }
    }

    private static final class BootStatus {
        final String state, outcome, action, reason, request, result, detail;

        BootStatus(Matcher record) {
            state = record.group(1);
            outcome = record.group(2);
            action = record.group(3);
            reason = record.group(4);
            request = record.group(5);
            result = record.group(6);
            detail = record.group(7);
        }
    }
}
