// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.view.Gravity;
import android.widget.Button;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;

/**
 * IpaEngine's first-run screen, in place of iDroid's guide: one page of checks (processor,
 * kernel, memory, storage, iOS installed, Android's background limits) and Continue, which
 * opens the home screen. iOS comes from the computer (tools/slim/install-slim.sh), so there is
 * no system to choose and nothing to download here.
 */
public final class IpaSetupActivity extends Activity {
    private Ui ui;
    private LinearLayout body;
    private Button next;

    @Override
    protected void attachBaseContext(android.content.Context base) {
        super.attachBaseContext(AppLanguage.wrap(ThemePrefs.wrap(base)));
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        ui = new Ui(this);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(ui.bg);
        HomeActivity.padForBars(root, ui.dp(24), ui.dp(16));

        LinearLayout head = new LinearLayout(this);
        head.setGravity(Gravity.CENTER_VERTICAL);
        ImageView logo = new ImageView(this);
        logo.setImageResource(R.mipmap.ic_launcher);
        HomeActivity.rounded(logo);
        head.addView(logo, new LinearLayout.LayoutParams(ui.dp(56), ui.dp(56)));
        android.widget.TextView title = ui.label(head, getText(R.string.welcome_title), 24, ui.textPrimary);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        title.setPadding(ui.dp(12), 0, 0, 0);
        root.addView(head);
        ui.text(root, getText(R.string.setup_body), 16, ui.textSecondary, ui.dp(8));

        ScrollView scroll = new ScrollView(this);
        body = new LinearLayout(this);
        body.setOrientation(LinearLayout.VERTICAL);
        scroll.addView(body);
        ui.column(body);
        root.addView(scroll, new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 0, 1));

        next = new Button(this);
        next.setText(R.string.setup_continue);
        ui.primary(next);
        next.setOnClickListener(v -> done());
        LinearLayout.LayoutParams lp = ui.wrap(ui.dp(12));
        root.addView(next, lp);
        setContentView(root);
    }

    @Override
    protected void onResume() {
        super.onResume();
        render();  // what was changed elsewhere (Settings, ADB, the computer) shows on coming back
    }

    private void render() {
        body.removeAllViews();
        boolean ok = true;

        Setup.CpuCheck cpu = Setup.checkCpu();
        String missing = cpu.missingRequired;
        ok &= missing == null;
        if (missing != null) {
            check(R.string.device_cpu, missing.isEmpty() ? getString(R.string.device_cpu_not64)
                    : getString(R.string.device_cpu_bad, missing), ui.error);
        } else if (cpu.emulated != null) {
            check(R.string.device_cpu, getString(R.string.device_cpu_emulated, cpu.emulated), ui.warn);
        } else {
            check(R.string.device_cpu, getString(R.string.device_cpu_ok), ui.ok);
        }

        boolean kernel = Setup.kernelOk(cpu.pauth);
        ok &= kernel;
        String release = Setup.kernelRelease().split("-")[0];
        check(R.string.device_kernel, kernel ? getString(R.string.device_kernel_ok, release)
                : Boolean.TRUE.equals(cpu.pauth) ? getString(R.string.device_kernel_bad_pac)
                : getString(R.string.device_kernel_bad, release, Setup.kernelMinVersion(cpu.pauth)),
                kernel ? ui.ok : ui.error);

        long memory = Setup.totalMemory(this);
        check(R.string.device_memory, Setup.bytes(memory), memory >= (5L << 30) ? ui.ok : ui.warn);
        check(R.string.device_storage, getString(R.string.device_storage_ok, Setup.bytes(Setup.freeStorage(this))),
                Setup.freeStorage(this) >= (4L << 30) ? ui.ok : ui.warn);

        boolean ios = Kernel.hasFirmware(this);
        ok &= ios;
        check(R.string.setup_ios, getString(ios ? R.string.setup_ios_ok : R.string.setup_ios_missing),
                ios ? ui.ok : ui.error);
        if (!ios) {
            ui.code(body, "sh tools/slim/install-slim.sh ROOT.tar");
            ui.button(body, getString(R.string.retry), v -> render());
        }

        ui.text(body, getText(R.string.setup_background), 13, ui.textSecondary, ui.dp(20));
        Setup.Phantom p = Setup.phantom(this);
        ok &= p != Setup.Phantom.ON;
        check(R.string.phantom_item, getString(p == Setup.Phantom.ON ? R.string.phantom_on
                : p == Setup.Phantom.ADB ? R.string.phantom_adb_confirmed
                : p == Setup.Phantom.OFF ? R.string.phantom_off : R.string.phantom_not_needed),
                p == Setup.Phantom.ON ? ui.error : ui.ok);
        if (p == Setup.Phantom.ON) phantom();

        boolean battery = Setup.batteryUnrestricted(this);
        check(R.string.battery_item, getString(battery ? R.string.battery_off : R.string.battery_on),
                battery ? ui.ok : ui.warn);
        if (!battery) ui.button(body, getString(R.string.battery_allow), v -> {
            try {
                startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                        Uri.parse("package:" + getPackageName())));
            } catch (RuntimeException e) {
                open(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS);
            }
        });

        next.setEnabled(ok);
        next.setAlpha(ok ? 1 : 0.4f);
    }

    /** How to lift Android's child process limit (Android 12 and later). */
    private void phantom() {
        if (Build.VERSION.SDK_INT >= 33 && Setup.developerOptions(this)) {
            ui.text(body, getText(R.string.phantom_how_settings), 15, ui.textPrimary, ui.dp(8));
            ui.button(body, getString(R.string.phantom_open_devoptions),
                    v -> open(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS));
            ui.text(body, getString(R.string.phantom_how_adb_fallback), 15, ui.textSecondary, ui.dp(8));
        } else {
            ui.text(body, getString(R.string.phantom_how_adb), 15, ui.textPrimary, ui.dp(8));
        }
        ui.code(body, Setup.PHANTOM_ADB_COMMANDS);
        LinearLayout row = new LinearLayout(this);
        Button copy = ui.button(row, getString(R.string.phantom_copy), null);
        copy.setOnClickListener(v -> {
            getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("adb", Setup.PHANTOM_ADB_COMMANDS));
            copy.setText(R.string.phantom_copied);
        });
        ui.button(row, getString(R.string.phantom_did_adb), v -> {
            Setup.phantomLiftedWithAdb(this);
            render();
        });
        body.addView(row);
    }

    private void done() {
        Setup.markDone(this);
        startActivity(new Intent(this, HomeActivity.class));
        finish();
    }

    private void check(int label, String finding, int color) {
        ui.check(body, getText(label), finding, color);
    }

    private void open(String action) {
        try {
            startActivity(new Intent(action));
        } catch (RuntimeException e) {
            startActivity(new Intent(Settings.ACTION_SETTINGS));
        }
    }
}
