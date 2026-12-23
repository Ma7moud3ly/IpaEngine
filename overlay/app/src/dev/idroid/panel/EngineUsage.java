// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.Context;
import android.os.Process;
import android.os.SystemClock;
import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.system.StructStat;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileReader;
import java.io.IOException;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

/**
 * What IpaEngine uses, for the home screen: the memory, processor time and child processes of
 * the app and everything it started, and the storage of its files. One thread at a time.
 */
final class EngineUsage {
    /** Android 12 on stops an app's child processes beyond this many, unless the limit is lifted. */
    static final int PROCESS_LIMIT = 32;
    /** The kernel keeps this much of a program's name (/proc/PID/comm). */
    private static final int COMM = 15;
    private static final long STORAGE_MS = 60_000;

    static final class Sample {
        /** Whether iOS runs, and how many processes the app has started. */
        boolean ios;
        int processes;
        /** Bytes of memory, shared memory split between its users. */
        long memory;
        /** The part of the whole processor used since the last sample (0 to 1), or -1. */
        float processor = -1;
        /** The names of iOS's programs, as the kernel cuts them. */
        final Set<String> programs = new HashSet<>();

        boolean runs(String program) {
            return program != null && programs.contains(program.length() > COMM ? program.substring(0, COMM) : program);
        }
    }

    private static long storage = -1, storageAt;  // guarded by the class

    private Map<Integer, Long> ticks = new HashMap<>();
    private long at;

    /** Not on the main thread. */
    Sample sample() {
        Sample s = new Sample();
        Map<Integer, Long> now = new HashMap<>();
        int uid = Process.myUid(), self = Process.myPid();
        long used = 0;
        String[] entries = new File("/proc").list();
        if (entries != null) for (String e : entries) {
            if (e.isEmpty() || e.charAt(0) < '0' || e.charAt(0) > '9') continue;
            String dir = "/proc/" + e;
            try {
                if (Os.stat(dir).st_uid != uid) continue;  // another app's
                int pid = Integer.parseInt(e);
                s.memory += memory(dir);
                long t = ticks(dir);
                now.put(pid, t);
                Long before = ticks.get(pid);
                used += before == null ? 0 : Math.max(0, t - before);
                if (pid == self) continue;
                s.processes++;
                if (Os.readlink(dir + "/exe").contains("/libikernel.so")) {
                    s.ios = true;
                    s.programs.add(line(dir + "/comm"));
                }
            } catch (ErrnoException | IOException | RuntimeException x) {
                // it has ended
            }
        }
        long time = SystemClock.elapsedRealtime();
        if (at != 0 && time > at) {
            float seconds = (time - at) / 1000f;
            s.processor = Math.min(1, used / (float) Os.sysconf(OsConstants._SC_CLK_TCK) / seconds
                    / Math.max(1, Os.sysconf(OsConstants._SC_NPROCESSORS_CONF)));
        }
        ticks = now;
        at = time;
        return s;
    }

    /** The bytes the app's files take on the phone (holes take none), measured once a minute. */
    static synchronized long storage(Context c) {
        long now = SystemClock.elapsedRealtime();
        if (storage < 0 || now - storageAt > STORAGE_MS) {
            storage = size(Kernel.home(c));
            storageAt = SystemClock.elapsedRealtime();
        }
        return storage;
    }

    private static long size(File f) {
        long n = 0;
        try {
            StructStat st = Os.lstat(f.getPath());
            n = st.st_blocks * 512;
            if (!OsConstants.S_ISDIR(st.st_mode)) return n;
        } catch (ErrnoException e) {
            return 0;
        }
        String[] names = f.list();
        if (names != null) for (String name : names) n += size(new File(f, name));
        return n;
    }

    private static long memory(String dir) throws IOException {
        try (BufferedReader r = new BufferedReader(new FileReader(dir + "/smaps_rollup"))) {
            for (String l; (l = r.readLine()) != null; )
                if (l.startsWith("Pss:")) return Long.parseLong(l.replaceAll("\\D", "")) << 10;
        }
        return 0;
    }

    /** Whether a program of iOS named `program` runs. */
    static boolean runs(String program) {
        String comm = program.length() > COMM ? program.substring(0, COMM) : program;
        int uid = Process.myUid();
        String[] entries = new File("/proc").list();
        if (entries != null) for (String e : entries) {
            if (e.isEmpty() || e.charAt(0) < '0' || e.charAt(0) > '9') continue;
            String dir = "/proc/" + e;
            try {
                if (Os.stat(dir).st_uid == uid && line(dir + "/comm").equals(comm)
                        && Os.readlink(dir + "/exe").contains("/libikernel.so")) return true;
            } catch (ErrnoException | IOException | RuntimeException x) {
                // it has ended
            }
        }
        return false;
    }

    /** Clock ticks of the processor used: fields 14 and 15, after the name in brackets. */
    static long ticks(String dir) throws IOException {
        String l = line(dir + "/stat");
        String[] f = l.substring(l.lastIndexOf(')') + 2).split(" ");
        return Long.parseLong(f[11]) + Long.parseLong(f[12]);
    }

    static String line(String file) throws IOException {
        try (BufferedReader r = new BufferedReader(new FileReader(file))) {
            String l = r.readLine();
            return l == null ? "" : l;
        }
    }
}
