// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.Context;
import android.graphics.Bitmap;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;

/**
 * App mode's start screen, over the panel until the app has its first picture: the app's icon
 * and name, what is happening, a bar, and IpaEngine's logo at the bottom. With no app chosen
 * (an import) IpaEngine's own logo and name take their place.
 *
 * The panel draws it: BootAnimation the pictures and the bar, PanelView's status the words. The
 * bar shows the share of the prefetch done; with no known end it runs from side to side.
 */
final class StartScreen {
    private static final long FRAME_MS = 33, IDLE_MS = 250, READ_MS = 500;
    /** Bytes fetched this recently (ms) count as fetching. */
    private static final long FETCHING_MS = 3000;
    private static final int NAME_MAX = 28;

    private final Context context;
    private final PanelView panel;
    private final Handler main = new Handler(Looper.getMainLooper());
    private boolean running;  // guarded by this

    // Main thread.
    private BootAnimation.Content content;
    private Bitmap icon;
    private String name = "", message = "";
    private float progress = -1;
    private long readAt, fetched = -1, fetchedAt;

    StartScreen(Context c, PanelView p) {
        context = c.getApplicationContext();
        panel = p;
    }

    /** Shows the app that app mode names, whenever the panel shows its start screen. Main thread. */
    void begin() {
        synchronized (this) { running = true; }
        message = context.getString(R.string.start_starting);
        progress = -1;
        fetched = -1;
        fetchedAt = 0;
        publish();
        main.removeCallbacks(tick);
        main.post(tick);
        new Thread(() -> {
            String id = IpaApps.current(context);
            IpaApps.App app = id.isEmpty() || id.equals(IpaApps.NONE) ? null : IpaApps.find(context, id);
            Bitmap picture = app == null ? null : IpaApps.icon(app);
            String title = app == null ? label() : app.name;
            main.post(() -> {
                icon = picture;
                name = title.length() > NAME_MAX ? title.substring(0, NAME_MAX - 1).trim() + "\u2026" : title;
                publish();
            });
        }, "start-screen").start();
    }

    /** Leaves the panel's words alone: a boot that failed says why there. Any thread. */
    synchronized void end() {
        running = false;
    }

    /** The activity is gone. Main thread. */
    void close() {
        end();
        main.removeCallbacks(tick);
        if (BootAnimation.content == content) BootAnimation.content = null;
    }

    private final Runnable tick = new Runnable() {
        @Override
        public void run() {
            boolean shown = BootAnimation.showing();
            long now = SystemClock.uptimeMillis();
            if (shown && now - readAt >= READ_MS) {
                readAt = now;
                update(now);
            }
            synchronized (StartScreen.this) {
                if (!running) return;
                if (shown) panel.setStatus(name, message);  // draws the next frame
            }
            main.postDelayed(this, shown ? FRAME_MS : IDLE_MS);
        }
    };

    private void update(long now) {
        FetchProgress.State s = FetchProgress.read(context);
        String says = context.getString(R.string.start_starting);
        float share = -1;
        if (s != null) {
            if (fetched >= 0 && s.fetched > fetched) fetchedAt = now;
            fetched = s.fetched;
            if (s.failing()) {
                says = context.getString(R.string.fetch_error);
            } else if (s.prefetching()) {
                share = (float) s.done / s.total;
                says = context.getString(R.string.start_fetching_percent, (int) (share * 100));
            } else if (fetchedAt != 0 && now - fetchedAt < FETCHING_MS) {
                says = context.getString(R.string.start_fetching);
            }
        }
        message = says;
        if (share != progress) {
            progress = share;
            publish();
        }
    }

    private void publish() {
        content = new BootAnimation.Content(icon, label(), progress);
        BootAnimation.content = content;
    }

    /** IpaEngine, as the launcher names it. */
    private String label() {
        return context.getApplicationInfo().loadLabel(context.getPackageManager()).toString();
    }
}
