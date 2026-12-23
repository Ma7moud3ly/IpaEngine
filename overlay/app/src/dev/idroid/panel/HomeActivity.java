// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Outline;
import android.graphics.Typeface;
import android.os.Build;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.ViewOutlineProvider;
import android.view.WindowInsets;
import android.widget.Button;
import android.widget.ImageButton;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.PopupMenu;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import android.window.OnBackInvokedDispatcher;

import java.util.List;

/**
 * IpaEngine's launcher screen: the IPAs installed in iOS (IpaApps), each opened with a tap
 * and with a menu to pin it to Android's launcher or uninstall it, and Import IPA, which picks
 * IPA files and installs them (InstallActivity, Installer). A phone not set up yet goes to
 * IpaSetupActivity first. OpenActivity starts it with IpaApps.EXTRA_APP for an app it cannot
 * open at once: it opens that app and closes, or says that the app is gone.
 */
public final class HomeActivity extends Activity {
    private static final int ASK_NOTIFICATIONS = 1;

    private Ui ui;
    private LinearLayout body;
    private int shown;  // the render that a scan's result is for
    private String look;  // the theme and language the screen was built with

    @Override
    protected void attachBaseContext(android.content.Context base) {
        super.attachBaseContext(AppLanguage.wrap(ThemePrefs.wrap(base)));
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        if (Setup.needed(this)) {
            startActivity(new Intent(this, IpaSetupActivity.class));
            finish();
            return;
        }
        if (openPinned(getIntent())) return;
        if (Build.VERSION.SDK_INT >= 33) takeBack();
        look = look();
        ui = new Ui(this);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(ui.bg);
        padForBars(root, ui.dp(24), ui.dp(16));

        LinearLayout head = new LinearLayout(this);
        head.setGravity(Gravity.CENTER_VERTICAL);
        ImageView logo = new ImageView(this);
        logo.setImageResource(R.mipmap.ic_launcher);
        rounded(logo);
        head.addView(logo, new LinearLayout.LayoutParams(ui.dp(48), ui.dp(48)));
        TextView title = ui.label(head, getApplicationInfo().loadLabel(getPackageManager()), 24, ui.textPrimary);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        title.setPadding(ui.dp(12), 0, 0, 0);
        title.setLayoutParams(new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        headButton(head, R.drawable.ic_ipa_github, R.string.home_github, v -> UpdateCheck.open(this, UpdateSite.home()));
        headButton(head, R.drawable.ic_ipa_gear, R.string.settings_title,
                v -> startActivity(new Intent(this, IpaSettingsActivity.class)));
        root.addView(head);

        ScrollView scroll = new ScrollView(this);
        body = new LinearLayout(this);
        body.setOrientation(LinearLayout.VERTICAL);
        scroll.addView(body);
        ui.column(body);
        root.addView(scroll, new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 0, 1));

        Button importIpa = new Button(this);
        importIpa.setText(R.string.home_import);
        ui.primary(importIpa);
        importIpa.setOnClickListener(v -> InstallActivity.pick(this));
        root.addView(importIpa, ui.wrap(ui.dp(12)));
        setContentView(root);

        if (Build.VERSION.SDK_INT >= 33
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, ASK_NOTIFICATIONS);
        if (saved == null) install(getIntent());
        UpdateCheck.onLaunch(this);  // a newer release on GitHub: offered in a dialog
    }

    /** A button at the end of the header: an icon, and what it does for a screen reader. */
    private void headButton(LinearLayout head, int icon, int label, View.OnClickListener click) {
        ImageButton b = new ImageButton(this);
        b.setImageResource(icon);
        b.setColorFilter(ui.textSecondary);
        b.setBackground(null);
        b.setContentDescription(getString(label));
        b.setOnClickListener(click);
        head.addView(b, new LinearLayout.LayoutParams(ui.dp(48), ui.dp(48)));
    }

    @android.annotation.TargetApi(33)
    private void takeBack() {
        getOnBackInvokedDispatcher().registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT,
                this::leave);
    }

    /** Back before Android 13. */
    @Override
    public void onBackPressed() {
        leave();
    }

    /** Back leaves IpaEngine: the iOS app's screen can be behind this one, and is not to show. */
    private void leave() {
        moveTaskToBack(true);
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        install(intent);
    }

    /** IPA files from InstallActivity: installs them under InstallDialog, on this screen. */
    private void install(Intent intent) {
        if (ui == null || intent == null || !Installer.ACTION.equals(intent.getAction())) return;
        IpaApps.startIos(this);
        Installer.handle(this, intent);
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (ui == null) return;
        if (!look().equals(look)) {  // changed in settings
            recreate();
            return;
        }
        render();  // an import may have finished meanwhile
    }

    private String look() {
        return ThemePrefs.mode(this) + " " + AppLanguage.saved(this);
    }

    /**
     * A start with EXTRA_APP: opens that app and finishes, or says that it is gone and leaves
     * the screen below, or a new home screen; false for any other start.
     */
    private boolean openPinned(Intent intent) {
        String id = intent == null ? null : intent.getStringExtra(IpaApps.EXTRA_APP);
        if (id == null) return false;
        new Thread(() -> {
            IpaApps.syncPins(this, IpaApps.list(this));
            IpaApps.App app = IpaApps.find(this, id);
            CharSequence name = app == null ? IpaApps.pinnedName(this, id) : null;
            runOnUiThread(() -> {
                if (app != null) {
                    IpaApps.open(this, app, true);
                    return;
                }
                Toast.makeText(this, name == null ? getString(R.string.home_gone)
                        : getString(R.string.home_gone_shortcut, name), Toast.LENGTH_LONG).show();
                if (isTaskRoot()) startActivity(new Intent(this, HomeActivity.class));
                finish();
            });
        }, "open-pinned").start();
        return true;
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        InstallActivity.picked(this, request, result, data);
    }

    /** Lists the apps: read on a thread (plists and icons), shown when it is done. */
    void render() {
        int at = ++shown;
        new Thread(() -> {
            List<IpaApps.App> apps = IpaApps.list(this);
            Bitmap[] icons = new Bitmap[apps.size()];
            for (int i = 0; i < icons.length; i++) icons[i] = IpaApps.icon(apps.get(i));
            String current = IpaApps.current(this);
            runOnUiThread(() -> {
                if (at != shown || isFinishing() || isDestroyed()) return;
                body.removeAllViews();
                if (apps.isEmpty()) {
                    ui.text(body, getText(R.string.home_empty), 16, ui.textSecondary, ui.dp(24));
                    return;
                }
                LinearLayout card = ui.card(body, getString(R.string.home_apps));
                for (int i = 0; i < icons.length; i++) row(card, apps.get(i), icons[i], apps.get(i).id.equals(current));
            });
            IpaApps.syncPins(this, apps);
        }, "home-apps").start();
    }

    private void row(LinearLayout card, IpaApps.App app, Bitmap icon, boolean current) {
        LinearLayout r = new LinearLayout(this);
        r.setGravity(Gravity.CENTER_VERTICAL);
        r.setPadding(ui.dp(16), ui.dp(10), ui.dp(16), ui.dp(10));
        r.setOnClickListener(v -> IpaApps.open(this, app, false));
        android.util.TypedValue ripple = new android.util.TypedValue();
        getTheme().resolveAttribute(android.R.attr.selectableItemBackground, ripple, true);
        r.setBackgroundResource(ripple.resourceId);

        ImageView image = new ImageView(this);
        if (icon != null) image.setImageBitmap(icon);
        else image.setImageResource(R.mipmap.ic_launcher);
        image.setScaleType(ImageView.ScaleType.CENTER_CROP);
        rounded(image);
        r.addView(image, new LinearLayout.LayoutParams(ui.dp(48), ui.dp(48)));

        LinearLayout texts = new LinearLayout(this);
        texts.setOrientation(LinearLayout.VERTICAL);
        texts.setPadding(ui.dp(14), 0, ui.dp(8), 0);
        ui.label(texts, app.name, 17, ui.textPrimary).setSingleLine(true);
        TextView id = ui.label(texts, app.id, 13, ui.textSecondary);
        id.setSingleLine(true);
        id.setEllipsize(android.text.TextUtils.TruncateAt.END);
        r.addView(texts, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        if (current) ui.label(r, getString(R.string.home_running), 13, ui.accent);
        ImageButton more = new ImageButton(this);
        more.setImageResource(R.drawable.ic_ipa_more);
        more.setColorFilter(ui.textSecondary);
        more.setBackground(null);
        more.setContentDescription(getString(R.string.home_more, app.name));
        more.setOnClickListener(v -> menu(v, app, icon));
        r.addView(more, new LinearLayout.LayoutParams(ui.dp(40), ui.dp(48)));
        card.addView(r);
    }

    private void menu(View anchor, IpaApps.App app, Bitmap icon) {
        PopupMenu menu = new PopupMenu(this, anchor);
        menu.getMenu().add(0, 1, 0, R.string.home_pin);
        menu.getMenu().add(0, 2, 1, R.string.home_uninstall);
        menu.setOnMenuItemClickListener(item -> {
            if (item.getItemId() == 1) {
                if (!IpaApps.pin(this, app, icon))
                    Toast.makeText(this, R.string.home_pin_unsupported, Toast.LENGTH_LONG).show();
            } else {
                confirmUninstall(app);
            }
            return true;
        });
        menu.show();
    }

    private void confirmUninstall(IpaApps.App app) {
        String detail = getString(R.string.home_uninstall_detail);
        if (IpaApps.isPinned(this, app.id)) detail += "\n\n" + getString(R.string.home_uninstall_shortcut);
        new AlertDialog.Builder(this)
                .setTitle(getString(R.string.home_uninstall_confirm, app.name))
                .setMessage(detail)
                .setNegativeButton(android.R.string.cancel, null)
                .setPositiveButton(R.string.home_uninstall, (d, w) -> {
                    Toast.makeText(this, getString(R.string.home_uninstalling, app.name), Toast.LENGTH_SHORT).show();
                    new Thread(() -> {
                        boolean ok = IpaApps.uninstall(this, app);
                        runOnUiThread(() -> {
                            MainActivity.finishVisible();
                            if (!ok) Toast.makeText(this, R.string.home_uninstall_failed, Toast.LENGTH_LONG).show();
                            if (!isFinishing() && !isDestroyed()) render();
                        });
                    }, "uninstall-ipa").start();
                })
                .show();
    }

    /** Clips `v` to an app icon's rounded square (iOS's corner). */
    static void rounded(View v) {
        v.setOutlineProvider(new ViewOutlineProvider() {
            @Override
            public void getOutline(View view, Outline o) {
                o.setRoundRect(0, 0, view.getWidth(), view.getHeight(), view.getWidth() * 0.225f);
            }
        });
        v.setClipToOutline(true);
    }

    /** Pads `v` by `side` and `extra`, plus the system bars where the app draws behind them. */
    static void padForBars(View v, int side, int extra) {
        v.setPadding(side, extra, side, extra);
        v.setOnApplyWindowInsetsListener((view, insets) -> {
            int left, top, right, bottom;
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets b = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                left = b.left; top = b.top; right = b.right; bottom = b.bottom;
            } else {
                left = insets.getSystemWindowInsetLeft();
                top = insets.getSystemWindowInsetTop();
                right = insets.getSystemWindowInsetRight();
                bottom = insets.getSystemWindowInsetBottom();
            }
            view.setPadding(left + side, top + extra, right + side, bottom + extra);
            return insets;
        });
    }
}
