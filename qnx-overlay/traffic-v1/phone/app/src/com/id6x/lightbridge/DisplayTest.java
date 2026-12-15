package com.id6x.lightbridge;

/** Monotonic one-shot test, independent of phone wall time and AMap. */
final class DisplayTest {
    static final String START = "com.id6x.lightbridge.DISPLAY_TEST_START";
    static final String STOP = "com.id6x.lightbridge.DISPLAY_TEST_STOP";
    static final int NONE = -2;
    static final int WITHDRAW = -1;

    private long start = -1;
    private int last;

    boolean active() { return start >= 0; }

    void start(long now) {
        start = now;
        last = 101;
    }

    void stop() {
        start = -1;
    }

    int step(long now) {
        if (!active()) return NONE;
        int seconds = 100 - (int) ((now - start) / 1000);
        if (seconds < 0 && last == 0) {
            stop();
            return WITHDRAW;
        }
        seconds = Math.max(0, seconds);
        if (seconds >= last) return NONE;
        last = seconds;
        if (seconds == 0) start = now - 100_000;
        return seconds;
    }
}
