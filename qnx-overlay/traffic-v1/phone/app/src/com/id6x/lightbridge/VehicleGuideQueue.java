package com.id6x.lightbridge;

import java.util.function.BooleanSupplier;

/** Main-thread control of one navigation launch at a time. */
final class VehicleGuideQueue<T> {
    interface Scheduler {
        void after(Runnable work, long delayMs);
        void remove(Runnable work);
    }

    interface Transport<T> {
        boolean warmMainMap();
        boolean launch(T request, boolean foreground);
        void stop(T request);
    }

    private final Scheduler scheduler;
    private final Transport<T> transport;
    private final long warmupMs;
    private Runnable pending;
    private boolean submitted;

    VehicleGuideQueue(Scheduler scheduler, Transport<T> transport, long warmupMs) {
        this.scheduler = scheduler;
        this.transport = transport;
        this.warmupMs = warmupMs;
    }

    void discardPending() {
        if (pending != null) scheduler.remove(pending);
        pending = null;
    }

    void start(T request, boolean foreground, BooleanSupplier eligible) {
        discardPending();
        if (!eligible.getAsBoolean()) return;
        if (foreground) {
            if (transport.launch(request, true)) submitted = true;
            return;
        }
        if (!transport.warmMainMap()) return;
        Runnable next = new Runnable() {
            @Override public void run() {
                if (pending != this) return;
                pending = null;
                if (eligible.getAsBoolean() && transport.launch(request, false)) submitted = true;
            }
        };
        pending = next;
        scheduler.after(next, warmupMs);
    }

    void cancel(T request) {
        discardPending();
        if (!submitted) return;
        submitted = false;
        transport.stop(request);
    }
}
