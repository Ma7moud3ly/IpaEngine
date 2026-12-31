// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.Context;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.system.StructStat;

import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;

/**
 * How much of iOS is downloaded: "small", what the first start needs and the rest on use, or
 * "full speed", with all of iOS's main files (the dyld cache; fwprep store's "full",
 * docs/lazy-store.md in IpaEngine). Keeps the choice; IosDownloadService runs the download.
 */
final class IosFull {
    /** What the setup downloads for it in all, and what it adds to an iOS installed without it, about. */
    static final long SETUP_SIZE = 2_800_000_000L, ADDED_SIZE = 2_100_000_000L;
    /** What the setup needs on the phone, about. */
    static final long SETUP_SPACE = 8_500_000_000L;
    /** Left free after it; fwprep store checks 500 MB by itself. */
    private static final long SPARE = 1_000_000_000L;

    /** The choice: small, full speed, paused by the user, all of it there. */
    static final int SMALL = 0, FULL = 1, PAUSED = 2, DONE = 3;

    /** MB of the IPSW an install keeps, so that the full download does not fetch them again. */
    private static final String KEEP = "900";
    private static final String PREFS = "ios-files", STATE = "state";
    private static final String CACHE = "root/private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld";
    /** The store says something twice a second, unless it reads iOS's tables or iOS keeps it busy. */
    private static final int SILENT_MS = 10 * 60_000;

    private IosFull() { }

    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
    }

    static int state(Context c) {
        return prefs(c).getInt(STATE, SMALL);
    }

    static void set(Context c, int state) {
        prefs(c).edit().putInt(STATE, state).commit();
    }

    /** Whether it is wanted and not all there. */
    static boolean unfinished(Context c) {
        int s = state(c);
        return s == FULL || s == PAUSED;
    }

    /** Whether this iOS has a store to fetch from: one unpacked whole from a computer has none. */
    static boolean offered(Context c) {
        return Kernel.hasFirmware(c) && new File(Kernel.home(c), "store.source").exists();
    }

    /** fwprep's options while it is wanted. */
    static List<String> keep(Context c) {
        return unfinished(c) ? Arrays.asList("-keep", KEEP) : Collections.<String>emptyList();
    }

    /** The bytes of the main files that are not on the phone. */
    static long missing(Context c) {
        File[] files = new File(Kernel.home(c), CACHE).listFiles();
        long n = 0;
        if (files == null) return 0;
        for (File f : files) {
            try {
                StructStat s = Os.stat(f.getPath());
                n += Math.max(0, s.st_size - s.st_blocks * 512);
            } catch (ErrnoException ignored) { }
        }
        return n;
    }

    /** The free storage it needs with this iOS. */
    static long space(Context c) {
        return missing(c) + SPARE;
    }

    static boolean metered(Context c) {
        return c.getSystemService(ConnectivityManager.class).isActiveNetworkMetered();
    }

    /** What the download tells while it runs. */
    interface Progress {
        void at(long done, long total);

        /** There is no connection; it goes on by itself. */
        void waiting();
    }

    /** The connection a download runs on: closing it stops the download. */
    static LocalSocket connect(Context c) throws IOException {
        LocalSocket s = new LocalSocket();
        try {
            s.connect(new LocalSocketAddress(new File(Kernel.home(c), "store.sock").getPath(),
                    LocalSocketAddress.Namespace.FILESYSTEM));
            s.setSoTimeout(SILENT_MS);
            return s;
        } catch (IOException e) {
            s.close();
            throw e;
        }
    }

    /** Fetches all that is missing, and returns once it is there. */
    static void fetch(Context c, LocalSocket s, Progress progress) throws IOException {
        s.getOutputStream().write("full\n".getBytes(StandardCharsets.US_ASCII));
        BufferedReader r = new BufferedReader(new InputStreamReader(s.getInputStream(), StandardCharsets.US_ASCII));
        for (String line; (line = r.readLine()) != null; ) {
            String[] w = line.split(" ");
            if (w[0].equals("ok")) return;
            if (w[0].equals("wait")) {
                progress.waiting();
            } else if (w[0].equals("progress") && w.length == 3) {
                progress.at(Long.parseLong(w[1]), Long.parseLong(w[2]));
            } else if (w[0].equals("err") && w.length == 2) {
                int e = Integer.parseInt(w[1]);
                throw new IOException(e == OsConstants.ENOSPC ? c.getString(R.string.full_no_space, Setup.bytes(space(c)))
                        : Os.strerror(e));
            }
        }
        throw new IOException("the lazy store ended (files/store.log)");
    }
}
