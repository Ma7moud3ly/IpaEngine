// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.net.LocalSocket;

import java.io.FilterInputStream;
import java.io.IOException;
import java.io.InputStream;

/**
 * A LocalSocket's input whose one-byte read reports a failed read (a reset connection, a
 * timeout) as an IOException. Android's own throws the exception twice in native code, which
 * aborts a debuggable app; its array read does not, so this reads into an array.
 */
final class SocketInput extends FilterInputStream {
    private final byte[] one = new byte[1];  // each link has a single reader

    private SocketInput(InputStream in) {
        super(in);
    }

    static InputStream of(LocalSocket s) throws IOException {
        return new SocketInput(s.getInputStream());
    }

    @Override
    public int read() throws IOException {
        return in.read(one, 0, 1) < 0 ? -1 : one[0] & 0xff;
    }
}
