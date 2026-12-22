// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.graphics.Bitmap;
import android.graphics.BitmapShader;
import android.graphics.Canvas;
import android.graphics.LinearGradient;
import android.graphics.Matrix;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.Shader;
import android.graphics.Typeface;
import android.os.SystemClock;

/**
 * What the panel shows while iOS is not there yet: IpaEngine's logo, half a green apple (left)
 * and half the Android robot (right). The two halves slide in from the sides and meet, then
 * the stem, the leaf, the antenna and the eye show. The launcher icon is the same picture
 * (tools/brand/gen_icon.py).
 *
 * In app mode StartScreen gives it more to show (content): the app's icon in the logo's place,
 * a bar under the panel's status, and the logo with IpaEngine's name at the bottom.
 *
 * The picture is a function of the time alone and is drawn in its own units: the design's
 * 1024 x 1024 canvas, moved so that its middle is at x = 0, y grows downwards.
 *
 * The Android robot is reproduced or modified from work created and shared by Google and used
 * according to terms described in the Creative Commons 3.0 Attribution License.
 */
final class BootAnimation {
    /** Seconds after which the picture holds still. */
    static final float INTRO = 1.2f;
    /** The picture's width and how far it reaches above and below the origin. */
    static final float WIDTH = 582, TOP = -364, BOTTOM = 354;

    /** What StartScreen adds to the picture. */
    static final class Content {
        /** The app's icon, or null: the logo stays in its place. */
        final Bitmap icon;
        final String brand;
        /** The bar's share from 0 to 1, or below 0 while the end is not known. */
        final float progress;

        Content(Bitmap icon, String brand, float progress) {
            this.icon = icon;
            this.brand = brand;
            this.progress = progress;
        }
    }

    /** Null outside app mode: the logo alone. */
    static volatile Content content;
    private static volatile long drawnAt;

    /** Whether the panel shows StartScreen's content now. */
    static boolean showing() {
        return content != null && drawnAt != 0 && SystemClock.uptimeMillis() - drawnAt < 600;
    }

    /** The panel's width in the picture's units (PanelView.SPLASH_WIDTH), for what is laid out by it. */
    private static final float PANEL = WIDTH / 0.22f;
    private static final float ICON = WIDTH / 2, ICON_CORNER = 0.2237f * WIDTH;  // half its side; iOS's corners
    /** The bar: how far below the picture (under the status's two lines), half its width, its height. */
    private static final float BAR_BELOW = 0.30f * PANEL, BAR_HALF = 0.25f * PANEL, BAR_HEIGHT = 0.008f * PANEL;
    private static final float BAR_RUNNER = 0.35f;  // the moving part's share of the bar
    private static final long BAR_LAP_MS = 1400;

    // Colours and shapes: as in tools/brand/gen_icon.py, on its canvas.
    private static final int APPLE_TOP = 0xFFC8E85A, APPLE_BOTTOM = 0xFF8CC63F;
    private static final int ROBOT_TOP = 0xFF45E08A, ROBOT_BOTTOM = 0xFF34C470;
    private static final int LEAF = 0xFFE6F5A8, STEM = 0xFF6B4A2E, WHITE = 0xFFFFFFFF;
    private static final float MIDDLE_X = 512, MIDDLE_Y = 516;
    private static final float STEM_WIDTH = 18, ANTENNA_WIDTH = 20;

    // The story, in seconds.
    private static final float MEET = 0.6f;                          // the halves have met
    private static final float DETAIL_IN = 0.55f, DETAIL_SET = 1.0f;  // stem, leaf, antenna, eye
    /** How far each half starts from its place. */
    private static final float SLIDE = 90;

    private final Paint apple = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint robot = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint plain = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint line = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Path fruit = new Path(), stem = new Path(), leaf = new Path();
    private final Path robotHalf = new Path(), antenna = new Path();
    private final Paint iconPaint = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.FILTER_BITMAP_FLAG);
    private final Paint brandPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Rect clip = new Rect();
    private Bitmap shaded;  // the icon iconPaint's shader is made of

    BootAnimation() {
        apple.setShader(new LinearGradient(221, 296, 451, 870, APPLE_TOP, APPLE_BOTTOM, Shader.TileMode.CLAMP));
        robot.setShader(new LinearGradient(0, 162, 0, 870, ROBOT_TOP, ROBOT_BOTTOM, Shader.TileMode.CLAMP));
        line.setStyle(Paint.Style.STROKE);
        line.setStrokeCap(Paint.Cap.ROUND);
        brandPaint.setColor(WHITE);
        brandPaint.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));

        fruit.moveTo(451, 338);
        fruit.cubicTo(415, 306, 370, 296, 326, 302);
        fruit.cubicTo(258, 312, 221, 378, 221, 474);
        fruit.cubicTo(221, 592, 262, 690, 322, 724);
        fruit.cubicTo(364, 746, 414, 738, 451, 714);
        fruit.close();
        fruit.addRoundRect(305, 760, 377, 870, 36, 36, Path.Direction.CW);  // the leg

        stem.moveTo(447, 336);
        stem.cubicTo(447, 300, 440, 272, 426, 248);
        leaf.moveTo(430, 262);
        leaf.cubicTo(392, 230, 344, 226, 310, 246);
        leaf.cubicTo(340, 286, 392, 292, 430, 262);
        leaf.close();

        robotHalf.moveTo(477, 227);  // the head: a quarter of an ellipse
        robotHalf.arcTo(new RectF(247, 227, 707, 577), 270, 90);
        robotHalf.lineTo(477, 402);
        robotHalf.close();
        robotHalf.moveTo(477, 426);  // the body, its outer corner rounded
        robotHalf.lineTo(707, 426);
        robotHalf.lineTo(707, 640);
        robotHalf.arcTo(new RectF(515, 544, 707, 736), 0, 90);
        robotHalf.lineTo(477, 736);
        robotHalf.close();
        robotHalf.addRoundRect(731, 426, 803, 656, 36, 36, Path.Direction.CW);  // the arm
        robotHalf.addRoundRect(551, 760, 623, 870, 36, 36, Path.Direction.CW);  // the leg
        antenna.moveTo(577, 244);
        antenna.lineTo(624, 162);
    }

    /** Draws the picture at `t` seconds, its origin at (cx, cy), `unit` pixels to a unit. */
    void draw(Canvas c, float cx, float cy, float unit, float t) {
        drawnAt = SystemClock.uptimeMillis();
        Content now = content;  // one read: StartScreen changes it meanwhile
        if (now == null || now.icon == null) drawLogo(c, cx, cy, unit, t);
        else drawIcon(c, now.icon, cx, cy, unit, t);
        if (now == null) return;
        float told = seg(t, INTRO - 0.6f, INTRO);  // with the panel's status
        drawBar(c, now.progress, cx, cy, unit, told);
        if (now.icon != null) drawBrand(c, now.brand, unit, t, told);
    }

    private void drawIcon(Canvas c, Bitmap icon, float cx, float cy, float unit, float t) {
        if (shaded != icon) {
            BitmapShader shader = new BitmapShader(icon, Shader.TileMode.CLAMP, Shader.TileMode.CLAMP);
            Matrix m = new Matrix();
            m.setScale(2 * ICON / icon.getWidth(), 2 * ICON / icon.getHeight());
            m.postTranslate(-ICON, -ICON);
            shader.setLocalMatrix(m);
            iconPaint.setShader(shader);
            shaded = icon;
        }
        float in = cubicOut(seg(t, 0, MEET));
        c.save();
        c.translate(cx, cy);
        c.scale(unit * (0.85f + 0.15f * in), unit * (0.85f + 0.15f * in));
        iconPaint.setAlpha((int) (255 * in));
        c.drawRoundRect(-ICON, -ICON, ICON, ICON, ICON_CORNER, ICON_CORNER, iconPaint);
        line.setStrokeWidth(4);  // an edge for a black icon
        line.setColor(WHITE);
        line.setAlpha((int) (40 * in));
        c.drawRoundRect(-ICON, -ICON, ICON, ICON, ICON_CORNER, ICON_CORNER, line);
        c.restore();
    }

    private void drawBar(Canvas c, float progress, float cx, float cy, float unit, float told) {
        if (told <= 0) return;
        float from = 0, to = progress;
        if (progress < 0) {
            float lap = SystemClock.uptimeMillis() % BAR_LAP_MS / (float) BAR_LAP_MS;
            to = lap * (1 + BAR_RUNNER);
            from = to - BAR_RUNNER;
        }
        from = Math.max(0, Math.min(1, from));
        to = Math.max(0, Math.min(1, to));
        float round = BAR_HEIGHT / 2;
        c.save();
        c.translate(cx, cy);
        c.scale(unit, unit);
        c.translate(-BAR_HALF, BOTTOM + BAR_BELOW);
        plain.setColor(WHITE);
        plain.setAlpha((int) (45 * told));
        c.drawRoundRect(0, 0, 2 * BAR_HALF, BAR_HEIGHT, round, round, plain);
        if (to > from) {
            plain.setColor(ROBOT_BOTTOM);
            plain.setAlpha((int) (255 * told));
            c.drawRoundRect(2 * BAR_HALF * from, 0, 2 * BAR_HALF * to, BAR_HEIGHT, round, round, plain);
        }
        c.restore();
    }

    /** The logo and IpaEngine's name, side by side at the panel's bottom. */
    private void drawBrand(Canvas c, String brand, float unit, float t, float told) {
        if (!c.getClipBounds(clip)) return;
        float panel = unit * PANEL, logo = 0.06f * panel, gap = 0.02f * panel;
        brandPaint.setTextSize(0.038f * panel);
        brandPaint.setAlpha((int) (200 * told));
        float left = clip.exactCenterX() - (logo + gap + brandPaint.measureText(brand)) / 2;
        float y = clip.bottom - 0.12f * panel, small = logo / WIDTH;
        drawLogo(c, left + logo / 2, y - (TOP + BOTTOM) / 2 * small, small, t);
        c.drawText(brand, left + logo + gap, y + brandPaint.getTextSize() * 0.36f, brandPaint);
    }

    private void drawLogo(Canvas c, float cx, float cy, float unit, float t) {
        c.save();
        c.translate(cx, cy);
        c.scale(unit, unit);
        c.translate(-MIDDLE_X, -MIDDLE_Y);

        float met = cubicOut(seg(t, 0, MEET));
        int halves = (int) (255 * Math.min(1, seg(t, 0, MEET) * 1.5f));
        float off = SLIDE * (1 - met);

        c.save();
        c.translate(-off, 0);
        apple.setAlpha(halves);
        c.drawPath(fruit, apple);
        c.restore();
        c.save();
        c.translate(off, 0);
        robot.setAlpha(halves);
        c.drawPath(robotHalf, robot);
        c.restore();

        float shown = cubicOut(seg(t, DETAIL_IN, DETAIL_SET));
        if (shown > 0) {
            int alpha = (int) (255 * shown);
            c.save();
            c.translate(0, 24 * (1 - shown));  // stem, leaf and antenna rise into place
            line.setStrokeWidth(STEM_WIDTH);
            line.setColor(STEM);
            line.setAlpha(alpha);
            c.drawPath(stem, line);
            plain.setColor(LEAF);
            plain.setAlpha(alpha);
            c.drawPath(leaf, plain);
            line.setStrokeWidth(ANTENNA_WIDTH);
            line.setColor(ROBOT_TOP);
            line.setAlpha(alpha);
            c.drawPath(antenna, line);
            c.restore();
            plain.setColor(WHITE);
            plain.setAlpha(alpha);
            c.drawCircle(582, 322, 21 * shown, plain);  // the eye
        }
        c.restore();
    }

    /** Where `t` is between `from` and `to`, from 0 to 1. */
    private static float seg(float t, float from, float to) {
        return Math.max(0, Math.min(1, (t - from) / (to - from)));
    }

    private static float cubicOut(float u) {
        float v = 1 - u;
        return 1 - v * v * v;
    }
}
