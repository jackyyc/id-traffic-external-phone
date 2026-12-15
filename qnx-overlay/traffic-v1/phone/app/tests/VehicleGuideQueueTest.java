package com.id6x.lightbridge;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

public final class VehicleGuideQueueTest {
    private static final class Stub implements VehicleGuideQueue.Scheduler, VehicleGuideQueue.Transport<String> {
        final List<String> events = new ArrayList<>();
        Runnable pending;
        boolean warmSucceeds = true;
        boolean launchSucceeds = true;
        boolean eligible = true;
        final VehicleGuideQueue<String> queue = new VehicleGuideQueue<>(this, this, 10_000L);

        @Override public void after(Runnable work, long delay) {
            if (delay != 10_000L || pending != null) throw new AssertionError("unexpected scheduling");
            pending = work;
        }
        @Override public void remove(Runnable work) {
            if (pending == work) pending = null;
        }
        @Override public boolean warmMainMap() { events.add("warm"); return warmSucceeds; }
        @Override public boolean launch(String route, boolean front) {
            events.add((front ? "front:" : "background:") + route);
            return launchSucceeds;
        }
        @Override public void stop(String request) { events.add("stop:" + request); }
        void start(String route, boolean front) { queue.start(route, front, () -> eligible); }
        void fire() {
            if (pending == null) throw new AssertionError("no deferred request");
            Runnable work = pending;
            pending = null;
            work.run();
        }
        void expect(String... expected) {
            if (!events.equals(Arrays.asList(expected))) throw new AssertionError(events.toString());
        }
    }

    public static void main(String[] args) {
        Stub normal = new Stub();
        normal.start("a", false);
        normal.expect("warm");
        normal.fire();
        normal.queue.cancel("cancel");
        normal.queue.cancel("duplicate");
        normal.expect("warm", "background:a", "stop:cancel");

        Stub changed = new Stub();
        changed.start("old", false);
        Runnable stale = changed.pending;
        changed.start("new", false);
        stale.run();
        changed.fire();
        changed.expect("warm", "warm", "background:new");

        Stub cancelled = new Stub();
        cancelled.start("not-yet", false);
        Runnable cancelledWork = cancelled.pending;
        cancelled.queue.cancel("cancel");
        cancelledWork.run();
        cancelled.expect("warm");

        Stub disconnected = new Stub();
        disconnected.start("not-current", false);
        disconnected.eligible = false;
        disconnected.fire();
        disconnected.expect("warm");

        Stub stopped = new Stub();
        stopped.start("stopped", false);
        Runnable stoppedWork = stopped.pending;
        stopped.queue.discardPending();
        stoppedWork.run();
        stopped.expect("warm");

        Stub failed = new Stub();
        failed.warmSucceeds = false;
        failed.start("no-fallback", false);
        if (failed.pending != null) throw new AssertionError("failed warm-up armed a request");
        failed.expect("warm");
        failed.launchSucceeds = false;
        failed.start("explicit-only", true);
        failed.queue.cancel("not-accepted");
        failed.expect("warm", "front:explicit-only");

        Stub current = new Stub();
        current.start("existing", false);
        current.fire();
        current.start("replacement", false);
        current.queue.cancel("cancel-active");
        current.expect("warm", "background:existing", "warm", "stop:cancel-active");

        System.out.println("VEHICLE_GUIDE_QUEUE_OK: ordering, replacement, cancel, link loss, shutdown, no fallback");
    }
}
