// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.Bundle;
import android.provider.Settings;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

/**
 * IpaEngine's settings: theme, language, graphics, running in the background, stopping iOS,
 * sharing logs, and the version and licenses. iDroid's settings (SettingsActivity) stay in the app
 * for MainActivity's own links.
 */
public final class IpaSettingsActivity extends Activity {
    private static final String UPSTREAM = "https://github.com/tiann/iDroid";

    private Ui ui;
    private LinearLayout body;

    @Override
    protected void attachBaseContext(android.content.Context base) {
        super.attachBaseContext(AppLanguage.wrap(ThemePrefs.wrap(base)));
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        ui = new Ui(this);
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(ui.bg);
        body = new LinearLayout(this);
        body.setOrientation(LinearLayout.VERTICAL);
        HomeActivity.padForBars(body, ui.dp(16), ui.dp(16));
        scroll.addView(body);
        setContentView(scroll);
    }

    @Override
    protected void onResume() {
        super.onResume();
        render();  // the battery setting may have changed meanwhile
    }

    private void render() {
        body.removeAllViews();
        TextView title = ui.label(body, getString(R.string.settings_title), 28, ui.textPrimary);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        title.setPadding(ui.dp(8), ui.dp(8), 0, ui.dp(4));

        LinearLayout g = ui.card(body, getString(R.string.ipa_settings_general));
        String[] themes = {getString(R.string.theme_system), getString(R.string.theme_light), getString(R.string.theme_dark)};
        ui.row(g, getString(R.string.settings_theme), themes[ThemePrefs.mode(this)], v ->
                ui.choose(getString(R.string.settings_theme), themes, ThemePrefs.mode(this), which -> {
                    ThemePrefs.setMode(this, which);
                    recreate();
                }));
        ui.row(g, getString(R.string.settings_language), AppLanguage.summary(this), v ->
                ui.choose(getString(R.string.settings_language), AppLanguage.labels(this), AppLanguage.selected(this), which -> {
                    AppLanguage.save(this, AppLanguage.TAGS[which]);
                    IosFiles.rootsChanged(this);
                    recreate();
                }));

        g = ui.card(body, getString(R.string.setup_ios));
        SharedPreferences display = getSharedPreferences(PhoneDisplay.PREFS, MODE_PRIVATE);
        String[] graphics = {getString(R.string.ipa_graphics_sharp), getString(R.string.ipa_graphics_fast)};
        int now = display.getInt(PhoneDisplay.SCALE, 3) == 2 ? 1 : 0;
        ui.row(g, getString(R.string.ipa_graphics), graphics[now], v ->
                ui.choose(getString(R.string.ipa_graphics), graphics, now, which -> {
                    if (which == now) return;
                    display.edit().putInt(PhoneDisplay.SCALE, which == 1 ? 2 : 3).commit();
                    Toast.makeText(this, R.string.ipa_graphics_next, Toast.LENGTH_LONG).show();
                    render();
                }));
        boolean battery = Setup.batteryUnrestricted(this);
        ui.row(g, getString(R.string.battery_item), getString(battery ? R.string.battery_off : R.string.battery_on),
                v -> allowBackground());
        ui.row(g, getString(R.string.ipa_settings_stop), getString(R.string.ipa_settings_stop_detail), v -> confirmStop());
        ui.row(g, getString(R.string.settings_logs), getString(R.string.settings_logs_detail), v -> shareLogs());

        g = ui.card(body, getString(R.string.ipa_settings_about));
        ui.noteRow(g, getString(R.string.settings_version, UpdateCheck.currentVersion(this)), null);
        ui.row(g, getString(R.string.ipa_settings_upstream, getString(R.string.upstream_version)), UPSTREAM.substring("https://".length()),
                v -> UpdateCheck.open(this, UPSTREAM));
        ui.row(g, getString(R.string.licenses_gpl), "GPL-3.0-or-later", v -> showAsset("LICENSE", getString(R.string.licenses_gpl)));
        ui.row(g, getString(R.string.licenses_notices), null, v -> showAsset("NOTICES.txt", getString(R.string.licenses_notices)));
        ui.text(body, getString(R.string.licenses_body), 13, ui.textSecondary, ui.dp(12));
        ui.text(body, getString(R.string.about_firmware), 13, ui.textSecondary, ui.dp(8));
    }

    private void allowBackground() {
        try {
            startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:" + getPackageName())));
        } catch (RuntimeException e) {
            try {
                startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
            } catch (RuntimeException ignored) {
                Toast.makeText(this, R.string.battery_on, Toast.LENGTH_LONG).show();
            }
        }
    }

    private void confirmStop() {
        new AlertDialog.Builder(this)
                .setTitle(R.string.ipa_settings_stop)
                .setMessage(R.string.ipa_settings_stop_confirm)
                .setNegativeButton(android.R.string.cancel, null)
                .setPositiveButton(R.string.running_stop, (d, w) -> StopRuntime.run(this))
                .show();
    }

    /** Collects the logs' ZIP on a thread, then opens the share sheet. */
    private void shareLogs() {
        Toast.makeText(this, R.string.ipa_settings_collecting, Toast.LENGTH_SHORT).show();
        android.content.Context app = getApplicationContext();
        new Thread(() -> {
            File zip;
            try {
                zip = LogShare.collect(app);
            } catch (IOException | RuntimeException e) {
                runOnUiThread(() -> Toast.makeText(this, e.toString(), Toast.LENGTH_LONG).show());
                return;
            }
            runOnUiThread(() -> {
                if (!isFinishing() && !isDestroyed()) LogShare.share(this, zip);
            });
        }, "share-logs").start();
    }

    /** An asset's text (the license, the notices) in a scrolling dialog. */
    private void showAsset(String name, String title) {
        String text;
        try (InputStream in = getAssets().open(name)) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
            text = out.toString(StandardCharsets.UTF_8.name());
        } catch (IOException e) {
            text = getString(R.string.licenses_missing, name);
        }
        TextView view = new TextView(this);
        view.setText(text);
        view.setTextSize(12);
        view.setTypeface(Typeface.MONOSPACE);
        view.setTextColor(ui.textPrimary);
        view.setTextIsSelectable(true);
        view.setPadding(ui.dp(20), ui.dp(8), ui.dp(20), ui.dp(8));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(view);
        new AlertDialog.Builder(this).setTitle(title).setView(scroll)
                .setPositiveButton(android.R.string.ok, null).show();
    }
}
