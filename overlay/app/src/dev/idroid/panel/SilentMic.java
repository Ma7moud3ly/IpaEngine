// SPDX-License-Identifier: GPL-3.0-or-later
package dev.idroid.panel;

import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.util.Log;

import java.io.File;

/**
 * Gives iOS a microphone that hears only silence while the real one is off ({@link MicLink}).
 * iOS's audio driver has an input device where these two pipes exist at boot, and an app that plays
 * and records at once gets no sound without one. Nothing is recorded: no one writes to the pipes.
 */
final class SilentMic {
    private static final String[] PIPES = {"mic-pcm.fifo", "mic-demand.fifo"};

    private SilentMic() {}

    /** Before each boot, after {@link MicLink#prepare}, which takes the pipes away. */
    static void prepare(File home) {
        for (String name : PIPES) {
            try {
                Os.mkfifo(new File(home, name).getPath(), 0600);
            } catch (ErrnoException e) {
                if (e.errno != OsConstants.EEXIST) Log.w("SilentMic", "No silent microphone", e);
            }
        }
    }
}
