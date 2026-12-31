// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.provider.DocumentsContract;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.util.Log;
import android.webkit.MimeTypeMap;
import android.widget.Toast;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;

/**
 * Shows Android's own picker where the iOS app shows iOS's in app mode: photos and videos, files,
 * and where to save a file. guest/board/ipa-back.c writes what is asked for into
 * /private/var/idroid/pick, in lines:
 *
 *   the request's number
 *   photos, videos, media (both), files or save
 *   how many at most; 0: any number
 *   for files: the MIME types, with spaces between
 *
 * What the user picks is copied into picked/NUMBER/N/NAME there. pick-answer then has the number and
 * a line with the path of each; no path: nothing was picked. The files to save are in
 * picked/NUMBER/save/N/NAME, and pick-answer has a path if they were saved. Main thread, but for the copies.
 */
final class AppPicker {
    static final int REQUEST = 0x4950;
    private static final long LOOK_MS = 200, SLOW_MS = 1000;
    private static final long MAX_BYTES = 64 << 10;
    private static final int MAX_NAME = 60;
    private static final String GUEST = "/private/var/idroid/";

    /** A request, as ipa-back wrote it. */
    private static final class Ask {
        final String id, kind;
        final int max;
        final String[] types;

        private Ask(String[] lines) {
            id = lines[0];
            kind = lines[1];
            max = Math.max(0, Integer.parseInt(lines[2]));
            types = lines.length > 3 && !lines[3].isEmpty() ? lines[3].split(" ") : new String[] {"*/*"};
        }

        /** The request in the file, or null. The number names a directory: digits only. */
        static Ask read(File f) {
            try {
                if (f.length() > MAX_BYTES) return null;
                String[] lines = new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8).split("\n");
                return lines.length >= 3 && lines[0].matches("[0-9]{1,19}") ? new Ask(lines) : null;
            } catch (IOException | NumberFormatException e) {
                return null;
            }
        }
    }

    private final Activity activity;
    private final File dir, asked, current;
    private final Handler main = new Handler(Looper.getMainLooper());

    AppPicker(Activity a) {
        activity = a;
        dir = dir(a);
        asked = new File(dir, "pick");
        current = new File(dir, "pick-now");  // kept until the answer: Android may make the activity anew
    }

    private static File dir(Context c) {
        return new File(Kernel.home(c), "root/private/var/idroid");
    }

    /** iOS is about to boot: what the last one asked goes, and the copies nobody took. */
    static void forget(Context c) {
        for (String name : new String[] {"pick", "pick-now", "pick-answer"}) new File(dir(c), name).delete();
        delete(new File(dir(c), "picked"));
    }

    /** Opens the pickers the app asks for, until stop. */
    void start() {
        stop();
        main.post(look);
    }

    void stop() {
        main.removeCallbacks(look);
    }

    private final Runnable look = new Runnable() {
        @Override
        public void run() {
            main.postDelayed(this, LOOK_MS);
            if (asked.exists() && asked.renameTo(current)) open();
        }
    };

    private void open() {
        Ask ask = Ask.read(current);
        if (ask == null) {
            current.delete();
            return;
        }
        try {
            // No user action: the window is not to become a small one, as when the user leaves.
            activity.startActivityForResult(intent(ask).addFlags(Intent.FLAG_ACTIVITY_NO_USER_ACTION), REQUEST);
        } catch (ActivityNotFoundException | SecurityException e) {
            Log.w("iDroid", "Android has no picker for the app's " + ask.kind, e);
            answer(dir, ask, new ArrayList<>());
        }
    }

    private Intent intent(Ask ask) {
        switch (ask.kind) {
            case "photos": return media(ask, "image/*");
            case "videos": return media(ask, "video/*");
            case "media": return media(ask, null);
            case "save": {
                File[] files = toSave(dir, ask);
                if (files.length != 1) return new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE);
                return new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                        .setType(type(files[0].getName())).putExtra(Intent.EXTRA_TITLE, files[0].getName());
            }
            default:
                return new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                        .setType(ask.types.length == 1 ? ask.types[0] : "*/*")
                        .putExtra(Intent.EXTRA_MIME_TYPES, ask.types)
                        .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, ask.max != 1);
        }
    }

    /** Android's photo picker, which needs no permission; before Android 13, its file picker. type: null for both. */
    private static Intent media(Ask ask, String type) {
        if (Build.VERSION.SDK_INT >= 33) {
            Intent i = new Intent(MediaStore.ACTION_PICK_IMAGES);
            if (type != null) i.setType(type);
            int limit = MediaStore.getPickImagesMaxLimit(), max = ask.max == 0 ? limit : Math.min(ask.max, limit);
            return max > 1 ? i.putExtra(MediaStore.EXTRA_PICK_IMAGES_MAX, max) : i;
        }
        return new Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType(type != null ? type : "*/*")
                .putExtra(Intent.EXTRA_MIME_TYPES, type != null ? new String[] {type} : new String[] {"image/*", "video/*"})
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, ask.max != 1);
    }

    /** Android's picker is closed. Copies on a thread of its own, then answers the app. */
    void result(int result, Intent data) {
        Ask ask = Ask.read(current);
        if (ask == null) return;
        List<Uri> uris = result == Activity.RESULT_OK && data != null ? uris(data) : new ArrayList<>();
        Context c = activity.getApplicationContext();
        Runnable slow = () -> Toast.makeText(c, R.string.pick_copying, Toast.LENGTH_LONG).show();
        main.postDelayed(slow, SLOW_MS);
        new Thread(() -> {
            List<String> paths = new ArrayList<>();
            boolean failed = false;
            try {
                if (ask.kind.equals("save")) save(c, dir, ask, uris, paths);
                else copy(c, dir, ask, uris, paths);
            } catch (IOException | RuntimeException e) {  // no space left, or what the other app's provider throws
                Log.w("iDroid", "cannot copy for the app", e);
                paths.clear();
                delete(new File(dir, "picked/" + ask.id));
                failed = true;
            }
            answer(dir, ask, paths);
            main.removeCallbacks(slow);
            if (failed) main.post(() -> Toast.makeText(c, R.string.pick_failed, Toast.LENGTH_LONG).show());
        }, "app-picker").start();
    }

    private static List<Uri> uris(Intent data) {
        List<Uri> uris = new ArrayList<>();
        ClipData clip = data.getClipData();
        for (int i = 0; clip != null && i < clip.getItemCount(); i++) uris.add(clip.getItemAt(i).getUri());
        if (uris.isEmpty()) uris.add(data.getData());
        uris.removeIf(u -> u == null || !ContentResolver.SCHEME_CONTENT.equals(u.getScheme()));
        return uris;
    }

    private static void copy(Context c, File dir, Ask ask, List<Uri> uris, List<String> paths) throws IOException {
        ContentResolver from = c.getContentResolver();
        for (int i = 0; i < uris.size() && (ask.max == 0 || i < ask.max); i++) {
            String place = "picked/" + ask.id + "/" + i, name = name(from, uris.get(i));
            File into = new File(dir, place);
            Files.createDirectories(into.toPath());
            try (InputStream in = from.openInputStream(uris.get(i))) {
                if (in == null) throw new FileNotFoundException(uris.get(i).toString());
                Files.copy(in, new File(into, name).toPath());
            }
            paths.add(GUEST + place + "/" + name);
        }
    }

    /** The files the app wants saved, in its order. No links: their names and what they hold are the app's. */
    private static File[] toSave(File dir, Ask ask) {
        List<File> files = new ArrayList<>();
        for (int i = 0; ; i++) {
            File[] one = new File(dir, "picked/" + ask.id + "/save/" + i).listFiles();
            if (one == null || one.length != 1) return files.toArray(new File[0]);
            if (Files.isRegularFile(one[0].toPath(), LinkOption.NOFOLLOW_LINKS)) files.add(one[0]);
        }
    }

    private static void save(Context c, File dir, Ask ask, List<Uri> uris, List<String> paths) throws IOException {
        ContentResolver to = c.getContentResolver();
        File[] files = toSave(dir, ask);
        for (int i = 0; i < files.length && !uris.isEmpty(); i++) {
            Uri place = uris.get(0);
            if (files.length > 1) {
                Uri folder = DocumentsContract.buildDocumentUriUsingTree(place, DocumentsContract.getTreeDocumentId(place));
                place = DocumentsContract.createDocument(to, folder, type(files[i].getName()), files[i].getName());
                if (place == null) throw new IOException("cannot make " + files[i].getName());
            }
            try (OutputStream out = to.openOutputStream(place, "wt")) {
                if (out == null) throw new FileNotFoundException(place.toString());
                Files.copy(files[i].toPath(), out);
            }
            paths.add("saved");
        }
        delete(new File(dir, "picked/" + ask.id));
    }

    private static void answer(File dir, Ask ask, List<String> paths) {
        StringBuilder text = new StringBuilder(ask.id).append('\n');
        for (String p : paths) text.append(p).append('\n');
        File made = new File(dir, "pick-answer.new");
        try {
            Files.write(made.toPath(), text.toString().getBytes(StandardCharsets.UTF_8));
            Files.move(made.toPath(), new File(dir, "pick-answer").toPath(), StandardCopyOption.REPLACE_EXISTING);
        } catch (IOException e) {
            Log.w("iDroid", "cannot answer the app's picker", e);
        }
        new File(dir, "pick-now").delete();
    }

    /** The document's name, fit for a file, with the extension of its type: iOS goes by it. */
    private static String name(ContentResolver from, Uri uri) {
        String name = null;
        try (Cursor c = from.query(uri, new String[] {OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst()) name = c.getString(0);
        }
        return fileName(name, MimeTypeMap.getSingleton().getExtensionFromMimeType(from.getType(uri)));
    }

    /** extension: that of the document's type, or null. */
    static String fileName(String name, String extension) {
        String s = name == null ? "" : name.replaceAll("[/\\\\\\p{Cntrl}]", "_").replaceAll("^[. ]+", "").trim();
        int dot = s.lastIndexOf('.');
        String base = dot > 0 ? s.substring(0, dot) : s, own = dot > 0 ? s.substring(dot + 1) : "";
        if (own.isEmpty() || own.length() > 12) {  // none, or a name with a dot in it
            base = s;
            own = extension == null ? "" : extension;
        }
        if (base.isEmpty()) base = "file";
        if (base.length() > MAX_NAME) base = base.substring(0, MAX_NAME);
        return own.isEmpty() ? base : base + "." + own;
    }

    private static String type(String name) {
        String own = name.substring(name.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT);
        String type = MimeTypeMap.getSingleton().getMimeTypeFromExtension(own);
        return type != null ? type : "application/octet-stream";
    }

    private static void delete(File f) {
        if (Files.isDirectory(f.toPath(), LinkOption.NOFOLLOW_LINKS)) {
            File[] all = f.listFiles();
            if (all != null) Arrays.asList(all).forEach(AppPicker::delete);
        }
        f.delete();
    }
}
