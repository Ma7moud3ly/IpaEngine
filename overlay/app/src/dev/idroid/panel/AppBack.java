// SPDX-License-Identifier: GPL-3.0-or-later
package dev.idroid.panel;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.system.StructPollfd;

import java.io.File;
import java.io.FileDescriptor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.IntConsumer;

/**
 * Android's back in app mode, for the iOS app first. A 'B' in ipa-board's FIFO app-open has the
 * app go back one step (guest/board/ipa-back.c); the answer comes in the FIFO app-back.
 */
final class AppBack {
    /** The app went back. */
    static final int DONE = 'D';
    /** The app wants iOS's back swipe (PanelView.backSwipe). */
    static final int SWIPE = 'S';
    /** The app shows its first screen, or did not answer. */
    static final int NONE = 'N';

    /** Longer than ipa-board waits for the app (kBackMs). */
    private static final int WAIT_MS = 1500;
    /** Backs asked and not answered yet, at most; more are dropped. */
    private static final int MAX_PENDING = 2;

    private static final ExecutorService THREAD = Executors.newSingleThreadExecutor();
    private static final Handler MAIN = new Handler(Looper.getMainLooper());
    private static int pending;  // main thread

    private AppBack() { }

    /** Asks the app to go back; `answer` gets DONE, SWIPE or NONE on the main thread. Main thread. */
    static void ask(Context c, IntConsumer answer) {
        if (pending >= MAX_PENDING) return;
        pending++;
        File dir = new File(Device.current(c).home(c), "root/private/var/idroid");
        THREAD.execute(() -> {
            int a = ask(dir);
            MAIN.post(() -> {
                pending--;
                answer.accept(a);
            });
        });
    }

    private static int ask(File dir) {
        FileDescriptor fd = null;
        try {
            fd = Os.open(new File(dir, "app-back").getPath(),
                    OsConstants.O_RDONLY | OsConstants.O_NONBLOCK | OsConstants.O_NOFOLLOW, 0);
            if (!OsConstants.S_ISFIFO(Os.fstat(fd).st_mode)
                    || !Installer.signal(new File(dir, "app-open"), (byte) 'B')) return NONE;
            StructPollfd poll = new StructPollfd();
            poll.fd = fd;
            poll.events = (short) OsConstants.POLLIN;
            long end = SystemClock.elapsedRealtime() + WAIT_MS;
            for (long left = WAIT_MS; left > 0; left = end - SystemClock.elapsedRealtime()) {
                try {
                    if (Os.poll(new StructPollfd[] {poll}, (int) left) == 0) break;
                    byte[] b = new byte[1];
                    return Os.read(fd, b, 0, 1) == 1 && (b[0] == DONE || b[0] == SWIPE) ? b[0] : NONE;
                } catch (ErrnoException e) {
                    if (e.errno != OsConstants.EINTR) throw e;
                }
            }
        } catch (ErrnoException | java.io.IOException e) {
            android.util.Log.i("AppBack", "no answer: " + e.getMessage());
        } finally {
            if (fd != null) try { Os.close(fd); } catch (ErrnoException ignored) { }
        }
        return NONE;
    }
}
