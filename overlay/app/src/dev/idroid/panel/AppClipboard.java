// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipDescription;
import android.content.ClipboardManager;
import android.os.Handler;
import android.os.Looper;
import android.os.PersistableBundle;
import android.util.Log;

import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;

/**
 * One clipboard for Android and the iOS app in app mode, for plain text. Android's text goes into
 * /private/var/idroid/clip-in when the app comes on the screen, and a 'C' in ipa-board's FIFO
 * app-open says so; what the app copies comes in clip-out (guest/board/ipa-back.c). iOS lets an app
 * read only the text it put there itself, so each app that comes on the screen is given it again.
 * Both files start with a line with the app's bundle ID; without text after it in clip-out, the app
 * copied something else, such as a picture. Main thread.
 */
final class AppClipboard {
    private static final long LOOK_MS = 200;
    /** In characters; ipa-back.c's kClipMost. Longer text stays where it is. */
    private static final int MOST = 100_000;
    /** In the description of a clip that came from iOS. */
    private static final String FROM_IOS = "ma7moud3ly.ipaengine.ios";

    private static final long FROM_APP = -1;

    private static long given;     // the time of the Android clip that iOS has; 0: none; FROM_APP: holder's own
    private static String holder;  // the bundle ID of the app that put it on iOS's clipboard
    private static long otherAt;   // when an app copied something that is not text

    private final Activity activity;
    private final ClipboardManager clipboard;
    private final File dir, in, out;
    private final Handler main = new Handler(Looper.getMainLooper());

    AppClipboard(Activity a) {
        activity = a;
        clipboard = a.getSystemService(ClipboardManager.class);
        dir = new File(Kernel.home(a), "root/private/var/idroid");
        in = new File(dir, "clip-in");
        out = new File(dir, "clip-out");
    }

    /** Takes what the app copies, until stop. */
    void start() {
        main.removeCallbacks(look);
        main.post(look);
        focused();
    }

    void stop() {
        main.removeCallbacks(look);
        take();
        if (in.delete()) given = 0;  // the app has not taken it: given again later
    }

    /** Gives Android's text to the app. Android lets an app read the clipboard only with the focus. */
    void focused() {
        if (!activity.hasWindowFocus()) return;
        take();
        ClipDescription about = clipboard.getPrimaryClipDescription();
        if (about == null || about.getTimestamp() <= otherAt || !about.hasMimeType("text/*")) return;
        String app = IpaApps.current(activity);
        PersistableBundle extras = about.getExtras();
        if (given == FROM_APP && extras != null && extras.getBoolean(FROM_IOS)) given = about.getTimestamp();
        if (about.getTimestamp() == given && app.equals(holder)) return;
        given = about.getTimestamp();
        holder = app;
        ClipData clip = clipboard.getPrimaryClip();
        CharSequence text = clip == null || clip.getItemCount() == 0 ? null : clip.getItemAt(0).getText();
        if (text == null || text.length() == 0 || text.length() > MOST) return;
        File made = new File(dir, "clip-now");
        try {
            Files.createDirectories(dir.toPath());
            Files.write(made.toPath(), (app + "\n" + text).getBytes(StandardCharsets.UTF_8));
            Files.move(made.toPath(), in.toPath(), StandardCopyOption.REPLACE_EXISTING);
        } catch (IOException e) {
            made.delete();
            Log.w("iDroid", "cannot give the app Android's clipboard", e);
            return;
        }
        Installer.signal(new File(dir, "app-open"), (byte) 'C');
    }

    private final Runnable look = new Runnable() {
        @Override
        public void run() {
            main.postDelayed(this, LOOK_MS);
            if (activity.hasWindowFocus()) take();
        }
    };

    /** Puts what the app copied on Android's clipboard, unless that has something newer. */
    private void take() {
        if (!out.exists()) return;
        long time = out.lastModified();
        String text = null;
        try {
            if (out.length() <= 4L * MOST) text = new String(Files.readAllBytes(out.toPath()), StandardCharsets.UTF_8);
        } catch (IOException e) {
            Log.w("iDroid", "cannot read what the app copied", e);
        }
        out.delete();
        ClipDescription about = clipboard.getPrimaryClipDescription();
        int line = text == null ? -1 : text.indexOf('\n');
        if (line < 0 || (about != null && about.getTimestamp() > time)) return;
        String app = text.substring(0, line);
        text = text.substring(line + 1);
        if (text.isEmpty()) {
            otherAt = time;
            return;
        }
        ClipData clip = ClipData.newPlainText("iOS", text);
        PersistableBundle extras = new PersistableBundle();
        extras.putBoolean(FROM_IOS, true);
        clip.getDescription().setExtras(extras);
        clipboard.setPrimaryClip(clip);
        given = FROM_APP;
        holder = app;
    }
}
