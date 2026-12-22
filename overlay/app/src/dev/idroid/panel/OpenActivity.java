// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;

/**
 * A pinned shortcut's start: opens the app in IpaApps.EXTRA_APP, with no screen of its own.
 * What cannot be done at once (setup, an app that is gone, an iOS to restart) goes to HomeActivity.
 */
public final class OpenActivity extends Activity {
    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        String id = getIntent().getStringExtra(IpaApps.EXTRA_APP);
        if (id == null || Setup.needed(this) || !IpaApps.openNow(this, id))
            startActivity(new Intent(this, HomeActivity.class).putExtra(IpaApps.EXTRA_APP, id));
        finish();  // after the start, so that it opens in this task
    }
}
