# SPDX-License-Identifier: GPL-3.0-or-later
"""Writes IpaEngine's icon: half a green apple (left) and half the Android robot (right).

  overlay/app/res/drawable/ic_launcher_foreground.xml   the launcher icon, in its colours
  overlay/app/res/drawable/ic_launcher_monochrome.xml   the icon in one colour, the eye a hole:
                                                        themed icons and notifications
  overlay/app/res/values/colors-ipa.xml                 the icon's background colour
  docs/images/logo.svg                                  the icon on a white rounded square

The shapes are drawn on a 1024 x 1024 canvas, as the design was. They are also in
overlay/app/src/dev/idroid/panel/BootAnimation.java, which draws them while iOS starts;
change them there and here together.

The Android robot is reproduced or modified from work created and shared by Google and used
according to terms described in the Creative Commons 3.0 Attribution License.

usage: python tools/brand/gen_icon.py
"""
import os

WHITE = "#FFFFFF"
APPLE = ("#C8E85A", "#8CC63F")  # top left, bottom right
ROBOT = ("#45E08A", "#34C470")  # top, bottom
LEAF, STEM = "#E6F5A8", "#6B4A2E"
STEM_WIDTH, ANTENNA_WIDTH = 18, 20

# The apple's half: a plain round fruit (no bite), its stem from the top middle, a leaf on it.
FRUIT = ("M451,338C415,306 370,296 326,302C258,312 221,378 221,474"
         "C221,592 262,690 322,724C364,746 414,738 451,714Z")
STEM_LINE = "M447,336C447,300 440,272 426,248"
LEAF_SHAPE = "M430,262C392,230 344,226 310,246C340,286 392,292 430,262Z"
# The robot's half: the head a quarter ellipse, the body's outer corner rounded.
HEAD = "M477,227A230,175 0 0 1 707,402H477Z"
BODY = "M477,426H707V640A96,96 0 0 1 611,736H477Z"
ANTENNA = "M577,244L624,162"
EYE = (582, 322, 21)


def round_rect(x, y, w, h, r):
    return (f"M{x + r},{y}H{x + w - r}A{r},{r} 0 0 1 {x + w},{y + r}V{y + h - r}"
            f"A{r},{r} 0 0 1 {x + w - r},{y + h}H{x + r}A{r},{r} 0 0 1 {x},{y + h - r}"
            f"V{y + r}A{r},{r} 0 0 1 {x + r},{y}Z")


def circle(cx, cy, r):
    return f"M{cx - r},{cy}A{r},{r} 0 1 0 {cx + r},{cy}A{r},{r} 0 1 0 {cx - r},{cy}Z"


LEFT_LEG = round_rect(305, 760, 72, 110, 36)
ARM = round_rect(731, 426, 72, 230, 36)
RIGHT_LEG = round_rect(551, 760, 72, 110, 36)

# The picture's middle, and how big it is on the launcher: the design's 1024 over the
# 72 dp a launcher shows of the 108 dp canvas.
MIDDLE, UNIT = (512, 516), 72 / 1024
REPO = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..")
RES = os.path.join(REPO, "overlay", "app", "res")


def gradient(colours, x1, y1, x2, y2):
    a, b = colours
    return (f'<aapt:attr name="android:fillColor"><gradient android:type="linear"'
            f' android:startX="{x1}" android:startY="{y1}" android:endX="{x2}" android:endY="{y2}"'
            f' android:startColor="{a}" android:endColor="{b}" /></aapt:attr>')


def fill(d, colours=None, colour=None, evenodd=False):
    rule = ' android:fillType="evenOdd"' if evenodd else ''
    if colour:
        return f'        <path android:fillColor="{colour}"{rule} android:pathData="{d}" />'
    return f'        <path android:pathData="{d}"{rule}>{colours}</path>'


def stroke(d, colour, width):
    return (f'        <path android:strokeColor="{colour}" android:strokeWidth="{width}"'
            f' android:strokeLineCap="round" android:pathData="{d}" />')


def vector(comment, body):
    tx, ty = 54 - MIDDLE[0] * UNIT, 54 - MIDDLE[1] * UNIT
    return f"""<?xml version="1.0" encoding="utf-8"?>
<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Written by tools/brand/gen_icon.py: {comment} -->
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    xmlns:aapt="http://schemas.android.com/aapt"
    android:width="108dp"
    android:height="108dp"
    android:viewportWidth="108"
    android:viewportHeight="108">
    <group
        android:translateX="{tx:g}"
        android:translateY="{ty:g}"
        android:scaleX="{UNIT:g}"
        android:scaleY="{UNIT:g}">
{body}
    </group>
</vector>
"""


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)


apple = gradient(APPLE, 221, 296, 451, 870)
robot = gradient(ROBOT, 0, 162, 0, 870)
write(os.path.join(RES, "drawable", "ic_launcher_foreground.xml"), vector("the launcher icon, in its colours.", "\n".join([
    fill(FRUIT, apple), fill(LEFT_LEG, apple),
    stroke(STEM_LINE, STEM, STEM_WIDTH), fill(LEAF_SHAPE, colour=LEAF),
    fill(HEAD, robot), fill(BODY, robot), fill(ARM, robot), fill(RIGHT_LEG, robot),
    stroke(ANTENNA, ROBOT[0], ANTENNA_WIDTH), fill(circle(*EYE), colour=WHITE),
])))
write(os.path.join(RES, "drawable", "ic_launcher_monochrome.xml"), vector("the icon in one colour, the eye a hole.", "\n".join([
    fill(FRUIT + LEFT_LEG + LEAF_SHAPE, colour=WHITE), stroke(STEM_LINE, WHITE, STEM_WIDTH),
    fill(HEAD + circle(*EYE), colour=WHITE, evenodd=True), fill(BODY + ARM + RIGHT_LEG, colour=WHITE),
    stroke(ANTENNA, WHITE, ANTENNA_WIDTH),
])))
write(os.path.join(RES, "values", "colors-ipa.xml"), f"""<?xml version="1.0" encoding="utf-8"?>
<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Written by tools/brand/gen_icon.py. -->
<resources>
    <color name="ipa_icon_background">{WHITE}</color>
</resources>
""")

cx, cy, r = EYE
write(os.path.join(REPO, "docs", "images", "logo.svg"), f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="512" height="512">
  <!-- SPDX-License-Identifier: GPL-3.0-or-later -->
  <!-- Written by tools/brand/gen_icon.py. The Android robot is reproduced or modified from work
       created and shared by Google and used according to terms described in the Creative
       Commons 3.0 Attribution License. -->
  <defs>
    <linearGradient id="apple" gradientUnits="userSpaceOnUse" x1="221" y1="296" x2="451" y2="870">
      <stop offset="0" stop-color="{APPLE[0]}"/><stop offset="1" stop-color="{APPLE[1]}"/></linearGradient>
    <linearGradient id="robot" gradientUnits="userSpaceOnUse" x1="0" y1="162" x2="0" y2="870">
      <stop offset="0" stop-color="{ROBOT[0]}"/><stop offset="1" stop-color="{ROBOT[1]}"/></linearGradient>
  </defs>
  <rect width="1024" height="1024" rx="230" fill="{WHITE}"/>
  <path fill="url(#apple)" d="{FRUIT}{LEFT_LEG}"/>
  <path fill="none" stroke="{STEM}" stroke-width="{STEM_WIDTH}" stroke-linecap="round" d="{STEM_LINE}"/>
  <path fill="{LEAF}" d="{LEAF_SHAPE}"/>
  <path fill="url(#robot)" d="{HEAD}{BODY}{ARM}{RIGHT_LEG}"/>
  <path fill="none" stroke="{ROBOT[0]}" stroke-width="{ANTENNA_WIDTH}" stroke-linecap="round" d="{ANTENNA}"/>
  <circle cx="{cx}" cy="{cy}" r="{r}" fill="{WHITE}"/>
</svg>
""")
