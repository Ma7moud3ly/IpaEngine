// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Rect;
import android.graphics.drawable.Icon;

import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;

/**
 * The IPAs installed in iOS, as the home screen shows them: opening one, uninstalling it and
 * pinning it to Android's launcher. App mode (root/private/var/idroid/app-mode) names the app
 * iOS opens. While iOS runs, a byte in the FIFO app-open there has ipa-board end the app that
 * runs and open the named one.
 */
final class IpaApps {
    /** App mode's word for "no app": iOS starts only to install (ipa-board opens nothing). */
    static final String NONE = "-";
    /** The extra of a pinned shortcut's intent: the bundle ID OpenActivity opens. */
    static final String EXTRA_APP = "ipa";

    /** An installed app. */
    static final class App {
        final String id, name;
        final File bundle;

        App(String id, String name, File bundle) {
            this.id = id;
            this.name = name;
            this.bundle = bundle;
        }
    }

    private IpaApps() { }

    private static File root(Context c) {
        return new File(Kernel.home(c), "root");
    }

    private static File appModeFile(Context c) {
        return new File(root(c), "private/var/idroid/app-mode");
    }

    /** The installed apps, by name; iDroid's own helpers left out. Not on the main thread. */
    static List<App> list(Context c) {
        List<App> apps = new ArrayList<>();
        File[] containers = new File(root(c), "private/var/containers/Bundle/Application").listFiles();
        if (containers == null) return apps;
        for (File container : containers) {
            File[] bundles = container.listFiles((d, n) -> n.endsWith(".app"));
            if (bundles == null) continue;
            for (File bundle : bundles) {
                Map<String, String> info = info(bundle);
                String id = info == null ? null : info.get("CFBundleIdentifier");
                if (id == null || id.startsWith("dev.idroid.")) continue;
                String name = info.get("CFBundleDisplayName");
                if (name == null || name.isEmpty()) name = info.get("CFBundleName");
                if (name == null || name.isEmpty()) name = bundle.getName().replaceFirst("\\.app$", "");
                apps.add(new App(id, name, bundle));
            }
        }
        Collections.sort(apps, (a, b) -> a.name.compareToIgnoreCase(b.name));
        return apps;
    }

    private static Map<String, String> info(File bundle) {
        File plist = new File(bundle, "Info.plist");
        if (!plist.isFile() || plist.length() > (4 << 20)) return null;
        try {
            return IpaPayload.read(Files.readAllBytes(plist.toPath()));
        } catch (IOException | RuntimeException e) {
            return null;
        }
    }

    /** The installed app with bundle ID `id`, or null. Not on the main thread. */
    static App find(Context c, String id) {
        for (App app : list(c)) if (app.id.equals(id)) return app;
        return null;
    }

    /** The app's icon: the biggest AppIcon / Icon PNG of its bundle (an iPhone's), or null. */
    static Bitmap icon(App app) {
        File[] pngs = app.bundle.listFiles((d, n) -> (n.startsWith("AppIcon") || n.startsWith("Icon"))
                && n.endsWith(".png") && !n.contains("~ipad"));
        File best = null;
        if (pngs != null) for (File f : pngs) if (best == null || f.length() > best.length()) best = f;
        return best == null ? null : CgbiPng.decode(best);
    }

    /** The bundle ID app mode opens now, or "" for none. */
    static String current(Context c) {
        try {
            String s = new String(Files.readAllBytes(appModeFile(c).toPath()), StandardCharsets.UTF_8).trim();
            int space = s.indexOf(' ');
            return space < 0 ? s : s.substring(0, space);
        } catch (IOException e) {
            return "";
        }
    }

    private static void setCurrent(Context c, String id) throws IOException {
        File f = appModeFile(c), whole = new File(f.getPath() + ".new");
        f.getParentFile().mkdirs();
        Files.write(whole.toPath(), (id + "\n").getBytes(StandardCharsets.UTF_8));
        Files.move(whole.toPath(), f.toPath(), StandardCopyOption.REPLACE_EXISTING, StandardCopyOption.ATOMIC_MOVE);
    }

    /** With no app chosen yet, iOS starts in app mode without one. */
    private static void prepareImport(Context c) {
        if (!current(c).isEmpty()) return;
        try {
            setCurrent(c, NONE);
        } catch (IOException e) {
            android.util.Log.w("IpaApps", "cannot write app mode", e);
        }
    }

    /**
     * For an import: starts iOS without its screen, unless it runs already. If it cannot start,
     * the panel opens and says why. Main thread.
     */
    static void startIos(Activity a) {
        Context c = a.getApplicationContext();
        prepareImport(c);
        BatteryLink.start(c);
        TorchLink.start(c);
        new Thread(() -> {
            synchronized (Kernel.class) {
                if (Kernel.boot(c) == Kernel.State.RUNNING) {
                    BackgroundService.start(c);
                    return;
                }
                BackgroundService.stop();
            }
            a.runOnUiThread(() -> {
                if (!a.isFinishing() && !a.isDestroyed()) showPanel(a);
            });
        }, "import-boot").start();
    }

    /**
     * Opens `app` in iOS: makes it app mode's and, if iOS runs another, has iOS switch to it.
     * An iOS that takes no switch (ipa-board not up yet) is restarted. With `finish`, `a` ends
     * once the app's screen is started.
     */
    static void open(Activity a, App app, boolean finish) {
        Context c = a.getApplicationContext();
        boolean other = !app.id.equals(current(c));
        try {
            setCurrent(c, app.id);
        } catch (IOException e) {
            android.widget.Toast.makeText(a, e.toString(), android.widget.Toast.LENGTH_LONG).show();
            if (finish) a.finish();
            return;
        }
        new Thread(() -> {
            boolean running = other && Kernel.panelAnswers(c);
            boolean switched = running && switchApp(c);
            boolean restart = running && !switched;
            if (restart) Kernel.restart(c);  // stops iOS; the panel's next start boots it
            a.runOnUiThread(() -> {
                if (restart) MainActivity.finishVisible();
                else if (switched) MainActivity.showStartScreen();
                showPanel(a);
                if (finish) a.finish();
            });
        }, "open-ipa").start();
    }

    /**
     * Opens the app with bundle ID `id` without a wait. Main thread. False, with nothing
     * changed, if it is not installed or iOS runs another app and takes no switch.
     */
    static boolean openNow(Activity a, String id) {
        Context c = a.getApplicationContext();
        if (!id.equals(current(c))) {
            boolean running = Kernel.panelAnswers(c);
            if (find(c, id) == null || (running && !Installer.listening(openFifo(c)))) return false;
            try {
                setCurrent(c, id);
            } catch (IOException e) {
                android.util.Log.w("IpaApps", "cannot write app mode", e);
                return false;
            }
            if (running && switchApp(c)) MainActivity.showStartScreen();
        }
        showPanel(a);
        return true;
    }

    /** Starts the panel; one already open comes to the front rather than a second one. */
    private static void showPanel(Activity a) {
        a.startActivity(new Intent(a, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
    }

    private static File openFifo(Context c) {
        return new File(root(c), "private/var/idroid/app-open");
    }

    /** Has ipa-board open the app that app mode names now; false if it does not listen. */
    private static boolean switchApp(Context c) {
        HomeReady.forget(c);  // written again once the app has its first picture
        MainActivity.awaitReady();
        return Installer.signal(openFifo(c), (byte) 'O');
    }

    /**
     * Uninstalls `app`: stops iOS if it runs, deletes the app's bundle container and its data
     * containers, and asks ipa-board to rebuild Launch Services' database at the next boot
     * (root/private/var/idroid/ls-rebuild). App mode falls back to "no app" if it named it,
     * and a pinned shortcut is disabled. Not on the main thread; false if a file stays.
     */
    static boolean uninstall(Context c, App app) {
        if (Kernel.panelAnswers(c)) Kernel.restart(c);
        File container = app.bundle.getParentFile();
        File bundles = new File(root(c), "private/var/containers/Bundle/Application");
        if (container == null || !bundles.equals(container.getParentFile())) return false;
        boolean ok = FirmwareInstall.deleteTree(container);
        File[] data = new File(root(c), "private/var/mobile/Containers/Data/Application").listFiles();
        if (data != null) for (File d : data) {
            File meta = new File(d, ".com.apple.mobile_container_manager.metadata.plist");
            if (!meta.isFile() || meta.length() > (1 << 20)) continue;
            try {
                Map<String, String> m = IpaPayload.read(Files.readAllBytes(meta.toPath()));
                if (m != null && app.id.equals(m.get("MCMMetadataIdentifier"))) ok &= FirmwareInstall.deleteTree(d);
            } catch (IOException | RuntimeException e) {
                android.util.Log.w("IpaApps", "cannot read " + meta, e);
            }
        }
        try {
            File marker = new File(root(c), "private/var/idroid/ls-rebuild");
            marker.getParentFile().mkdirs();
            marker.createNewFile();
            if (app.id.equals(current(c))) setCurrent(c, NONE);
        } catch (IOException e) {
            android.util.Log.w("IpaApps", "cannot mark the uninstall", e);
            ok = false;
        }
        ShortcutManager sm = c.getSystemService(ShortcutManager.class);
        if (sm != null) {
            try {
                sm.disableShortcuts(Collections.singletonList(shortcutId(app.id)));
            } catch (RuntimeException e) {
                android.util.Log.w("IpaApps", "cannot disable the shortcut", e);
            }
        }
        return ok;
    }

    private static String shortcutId(String id) {
        return "ipa:" + id;
    }

    /**
     * Asks the launcher to pin a shortcut that opens `app` (OpenActivity with EXTRA_APP). The
     * icon is the app's, on an adaptive icon's layer: the visible middle 72 of 108 units.
     * False if the launcher cannot pin shortcuts.
     */
    static boolean pin(Context c, App app, Bitmap icon) {
        ShortcutManager sm = c.getSystemService(ShortcutManager.class);
        if (sm == null || !sm.isRequestPinShortcutSupported()) return false;
        ShortcutInfo info = new ShortcutInfo.Builder(c, shortcutId(app.id))
                .setShortLabel(app.name)
                .setIcon(icon == null ? Icon.createWithResource(c, R.mipmap.ic_launcher) : adaptive(icon))
                .setIntent(shortcutIntent(c, app.id))
                .build();
        try {
            if (sm.getPinnedShortcuts().stream().anyMatch(s -> s.getId().equals(info.getId())))
                sm.enableShortcuts(Collections.singletonList(info.getId()));
            return sm.requestPinShortcut(info, null);
        } catch (RuntimeException e) {
            android.util.Log.w("IpaApps", "cannot pin", e);
            return false;
        }
    }

    private static Intent shortcutIntent(Context c, String id) {
        return new Intent(Intent.ACTION_VIEW).setClass(c, OpenActivity.class)
                .putExtra(EXTRA_APP, id).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
    }

    /** Points the shortcuts pinned by an earlier version, which start HomeActivity, at OpenActivity. */
    static void updatePins(Context c) {
        ShortcutManager sm = c.getSystemService(ShortcutManager.class);
        if (sm == null) return;
        try {
            List<ShortcutInfo> old = new ArrayList<>();
            for (ShortcutInfo s : sm.getPinnedShortcuts()) {
                Intent i = s.getIntent();
                String id = i == null ? null : i.getStringExtra(EXTRA_APP);
                if (id == null || i.getComponent() == null
                        || !HomeActivity.class.getName().equals(i.getComponent().getClassName())) continue;
                old.add(new ShortcutInfo.Builder(c, s.getId()).setIntent(shortcutIntent(c, id)).build());
            }
            if (!old.isEmpty()) sm.updateShortcuts(old);
        } catch (RuntimeException e) {
            android.util.Log.w("IpaApps", "cannot update the shortcuts", e);
        }
    }

    private static Icon adaptive(Bitmap icon) {
        int size = 432, inset = size / 6;  // 108 units, 18 of margin
        Bitmap b = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888);
        Canvas canvas = new Canvas(b);
        canvas.drawColor(edgeColor(icon));
        canvas.drawBitmap(icon, null, new Rect(inset, inset, size - inset, size - inset), null);
        return Icon.createWithAdaptiveBitmap(b);
    }

    /** The mean of the icon's border pixels: the layer's margin, seen only as the icon moves. */
    private static int edgeColor(Bitmap icon) {
        int w = icon.getWidth(), h = icon.getHeight();
        long r = 0, g = 0, bl = 0, n = 0;
        for (int i = 0; i < w; i++) for (int y : new int[] {0, h - 1}) {
            int p = icon.getPixel(i, y);
            r += Color.red(p); g += Color.green(p); bl += Color.blue(p); n++;
        }
        for (int j = 0; j < h; j++) for (int x : new int[] {0, w - 1}) {
            int p = icon.getPixel(x, j);
            r += Color.red(p); g += Color.green(p); bl += Color.blue(p); n++;
        }
        return n == 0 ? Color.BLACK : Color.rgb((int) (r / n), (int) (g / n), (int) (bl / n));
    }
}
