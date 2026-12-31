// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;

import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;

/**
 * Opens in Android the links the iOS app opens outside itself in app mode: a site's Android app or
 * the browser takes a web page. guest/board/ipa-back.c writes each to /private/var/idroid/open-link.
 * One that came while the app was not on the screen is dropped. Main thread.
 */
final class AppLink {
    private static final long LOOK_MS = 200;
    private static final long MAX_BYTES = 64 << 10;
    /** Only these: an app in iOS chooses the link, and others could reach into Android's apps. */
    private static final List<String> SCHEMES = Arrays.asList("http", "https", "mailto", "tel", "sms");

    private final Activity activity;
    private final File file;
    private final Handler main = new Handler(Looper.getMainLooper());

    AppLink(Activity a) {
        activity = a;
        file = new File(Kernel.home(a), "root/private/var/idroid/open-link");
    }

    /** Opens the links that come, until stop. */
    void start() {
        stop();
        file.delete();
        main.post(look);
    }

    void stop() {
        main.removeCallbacks(look);
    }

    private final Runnable look = new Runnable() {
        @Override
        public void run() {
            main.postDelayed(this, LOOK_MS);
            if (file.exists()) open();
        }
    };

    private void open() {
        String link = null;
        try {
            if (file.length() <= MAX_BYTES) link = new String(Files.readAllBytes(file.toPath()), StandardCharsets.UTF_8);
        } catch (IOException e) {
            Log.w("iDroid", "cannot read the app's link", e);
        }
        file.delete();
        if (link == null) return;
        Uri uri = Uri.parse(link.trim());
        if (uri.getScheme() == null || !SCHEMES.contains(uri.getScheme().toLowerCase(Locale.ROOT))) return;
        try {
            activity.startActivity(new Intent(Intent.ACTION_VIEW, uri.normalizeScheme())
                    .addCategory(Intent.CATEGORY_BROWSABLE).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        } catch (ActivityNotFoundException | SecurityException e) {
            Log.w("iDroid", "nothing in Android opens the app's link", e);
        }
    }
}
