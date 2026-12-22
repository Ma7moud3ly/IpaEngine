// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.nio.file.Files;
import java.util.zip.DataFormatException;
import java.util.zip.Inflater;

/**
 * Reads a PNG of an iOS app, also in Xcode's crushed form (a CgBI chunk before IHDR, raw
 * deflate without zlib's header, pixels as premultiplied BGRA), which Android cannot read.
 */
final class CgbiPng {
    private static final long MAX_FILE = 4L << 20;

    private CgbiPng() { }

    /** The picture in `f`, or null when it cannot be read. */
    static Bitmap decode(File f) {
        try {
            if (f.length() > MAX_FILE) return null;
            byte[] b = Files.readAllBytes(f.toPath());
            if (b.length < 16 || !"CgBI".equals(new String(b, 12, 4, "US-ASCII")))
                return BitmapFactory.decodeByteArray(b, 0, b.length);
            return crushed(b);
        } catch (IOException | DataFormatException | RuntimeException e) {
            return null;
        }
    }

    private static Bitmap crushed(byte[] b) throws DataFormatException, IOException {
        int width = 0, height = 0, type = -1;
        ByteArrayOutputStream idat = new ByteArrayOutputStream();
        for (int at = 8; at + 8 <= b.length; ) {
            int len = be32(b, at);
            String name = new String(b, at + 4, 4, "US-ASCII");
            int data = at + 8;
            if (len < 0 || data + len > b.length) return null;
            if (name.equals("IHDR")) {
                width = be32(b, data);
                height = be32(b, data + 4);
                if (b[data + 8] != 8) return null;  // 8 bits a sample only
                type = b[data + 9];
            } else if (name.equals("IDAT")) {
                idat.write(b, data, len);
            } else if (name.equals("IEND")) {
                break;
            }
            at = data + len + 4;  // and the CRC
        }
        int bpp = type == 6 ? 4 : type == 2 ? 3 : 0;
        if (bpp == 0 || width <= 0 || height <= 0 || (long) width * height > 4096 * 4096) return null;
        int stride = width * bpp;
        byte[] raw = new byte[(stride + 1) * height];
        Inflater in = new Inflater(true);  // raw deflate
        in.setInput(idat.toByteArray());
        int got = 0;
        while (got < raw.length && !in.finished()) {
            int n = in.inflate(raw, got, raw.length - got);
            if (n == 0 && (in.needsInput() || in.needsDictionary())) break;
            got += n;
        }
        in.end();
        if (got < raw.length) return null;

        int[] argb = new int[width * height];
        byte[] prev = new byte[stride], line = new byte[stride];
        for (int y = 0; y < height; y++) {
            int row = y * (stride + 1), filter = raw[row];
            for (int x = 0; x < stride; x++) {
                int v = raw[row + 1 + x] & 0xff;
                int a = x >= bpp ? line[x - bpp] & 0xff : 0, up = prev[x] & 0xff;
                int c = x >= bpp ? prev[x - bpp] & 0xff : 0;
                switch (filter) {
                    case 1: v += a; break;
                    case 2: v += up; break;
                    case 3: v += (a + up) >> 1; break;
                    case 4: v += paeth(a, up, c); break;
                    default: break;
                }
                line[x] = (byte) v;
            }
            for (int x = 0; x < width; x++) {
                int p = x * bpp;
                int blue = line[p] & 0xff, green = line[p + 1] & 0xff, red = line[p + 2] & 0xff;
                int alpha = bpp == 4 ? line[p + 3] & 0xff : 255;
                if (alpha > 0 && alpha < 255) {  // to straight colour
                    red = Math.min(255, red * 255 / alpha);
                    green = Math.min(255, green * 255 / alpha);
                    blue = Math.min(255, blue * 255 / alpha);
                }
                argb[y * width + x] = alpha << 24 | red << 16 | green << 8 | blue;
            }
            byte[] t = prev;
            prev = line;
            line = t;
        }
        return Bitmap.createBitmap(argb, width, height, Bitmap.Config.ARGB_8888);
    }

    private static int paeth(int a, int b, int c) {
        int p = a + b - c, pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
        return pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
    }

    private static int be32(byte[] b, int at) {
        return (b[at] & 0xff) << 24 | (b[at + 1] & 0xff) << 16 | (b[at + 2] & 0xff) << 8 | (b[at + 3] & 0xff);
    }
}
