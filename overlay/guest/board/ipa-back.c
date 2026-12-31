// SPDX-License-Identifier: GPL-3.0-or-later
// ipa-back.dylib: Android's back inside an iOS app (docs/ipa-board.md in IpaEngine). ikernel
// inserts it into the app's own process in app mode (guest_env in kernel/proc.cpp).
//
// ipa-board posts the notification kAsk at a back. The library goes back one step and answers:
//   kDone   the app took the back
//   kSwipe  the app takes iOS's own back swipe, from the left edge: Android is to draw one
//   kNone   nothing to go back to: the app shows its first screen
// It also has Android open the links the app opens outside itself (openLink).
//
// A step is, in this order: closes the keyboard; cancels an alert; a web view's last page, where
// it takes back swipes; Flutter's popRoute; Compose's back gesture; ends a search; pops a
// navigation controller; dismisses what is presented; any web view's last page.
//
// It also keeps Flutter's drawing in 8-bit colour (infoValue), and says in which orientations the
// app's screen can be shown now (turnsChanged).
//
// It asks whether the app may send notifications (requestNotifications), as SpringBoard does on an
// iPhone.
//
// Where the app shows iOS's picker for photos or files, Android's opens instead (pickerAppeared).
//
// It gives the app the text on Android's clipboard, and Android what the app copies (takeClip, copied).
//
// No iOS SDK: libSystem alone, UIKit through the Objective-C runtime. All on the main queue but the
// notification itself.

typedef void *id;
typedef void *SEL;
typedef void *Class;
typedef signed char BOOL;

extern int gettimeofday(void *tv, void *tz);
extern void *dlsym(void *handle, const char *symbol);
extern unsigned notify_post(const char *name);
extern unsigned notify_register_dispatch(const char *name, int *token, void *queue, void *handler);
extern unsigned notify_register_check(const char *name, int *token);
extern unsigned notify_set_state(int token, unsigned long state);
extern unsigned long dispatch_time(unsigned long when, long delta);
extern void dispatch_after_f(unsigned long when, void *queue, void *arg, void (*fn)(void *));
extern void *dispatch_get_global_queue(long priority, unsigned long flags);
extern char _dispatch_main_q[];

#define RTLD_DEFAULT ((void *)-2)

static const char kAsk[] = "ma7moud3ly.ipaengine.back";
static const char kDone[] = "ma7moud3ly.ipaengine.back.done";
static const char kSwipe[] = "ma7moud3ly.ipaengine.back.swipe";
static const char kNone[] = "ma7moud3ly.ipaengine.back.none";

static id (*getClass)(const char *);
static SEL (*selector)(const char *);
static void *msgSend;
static id (*instanceMethod)(Class, SEL);
static void *(*setImplementation)(id, void *);
static void *(*implementation)(id);

#define M0(R, o, s) ((R(*)(id, SEL))msgSend)((id)(o), selector(s))
#define M1(R, o, s, T1, a) ((R(*)(id, SEL, T1))msgSend)((id)(o), selector(s), a)
#define M2(R, o, s, T1, a, T2, b) ((R(*)(id, SEL, T1, T2))msgSend)((id)(o), selector(s), a, b)

static int can(id o, const char *s) { return o && M1(BOOL, o, "respondsToSelector:", SEL, selector(s)); }

// Whether o is of the class named cls. A class the app does not have is no one's.
static int is(id o, const char *cls) {
  id c = getClass(cls);
  return o && c && M1(BOOL, o, "isKindOfClass:", id, c);
}

static id get(id o, const char *s) { return can(o, s) ? M0(id, o, s) : 0; }

static long count(id array) { return array ? M0(long, array, "count") : 0; }
static id at(id array, long i) { return M1(id, array, "objectAtIndex:", long, i); }

static BOOL g_keyboard;  // on the screen

// The window that takes the app's input.
static id keyWindow(id app) {
  id scenes = M0(id, M0(id, app, "connectedScenes"), "allObjects"), found = 0;
  for (long i = 0; i < count(scenes); i++) {
    id scene = at(scenes, i);
    if (!is(scene, "UIWindowScene")) continue;
    id w = get(scene, "keyWindow");
    if (w && M0(id, w, "rootViewController")) return w;
    id all = M0(id, scene, "windows");
    for (long j = 0; j < count(all) && !found; j++) {
      w = at(all, j);
      if (!M0(BOOL, w, "isHidden") && M0(double, w, "windowLevel") == 0 && M0(id, w, "rootViewController")) found = w;
    }
  }
  return found;
}

// The view controller presented last over vc, or vc. A search is not one: goNative ends it.
static id topOf(id vc) {
  for (int i = 0; vc && i < 32; i++) {
    id next = M0(id, vc, "presentedViewController");
    if (!next || next == vc || M0(BOOL, next, "isBeingDismissed") || is(next, "UISearchController")) break;
    vc = next;
  }
  return vc;
}

static int shown(id vc) {
  if (!M0(BOOL, vc, "isViewLoaded")) return 0;
  id view = M0(id, vc, "view");
  return M0(id, view, "window") && !M0(BOOL, view, "isHidden");
}

// The first of vc's visible controllers that fits, the innermost first.
static id findController(id vc, int (*fits)(id), int depth) {
  id children = M0(id, vc, "childViewControllers");
  for (long i = count(children); depth < 64 && i-- > 0;) {
    id child = at(children, i);
    id found = shown(child) ? findController(child, fits, depth + 1) : 0;
    if (found) return found;
  }
  return fits(vc) ? vc : 0;
}

// The first of view's visible views that fits, the one in front first.
static id findView(id view, int (*fits)(id), int depth) {
  if (M0(BOOL, view, "isHidden")) return 0;
  id children = M0(id, view, "subviews");
  for (long i = count(children); depth < 128 && i-- > 0;) {
    id found = findView(at(children, i), fits, depth + 1);
    if (found) return found;
  }
  return fits(view) ? view : 0;
}

static int isFlutter(id vc) { return is(vc, "FlutterViewController") && can(vc, "popRoute"); }

static id activeSearch(id nav) {
  id search = get(get(M0(id, nav, "topViewController"), "navigationItem"), "searchController");
  return search && M0(BOOL, search, "isActive") ? search : 0;
}

static int hasBack(id vc) {
  return is(vc, "UINavigationController") && (count(M0(id, vc, "viewControllers")) > 1 || activeSearch(vc));
}

static int isWebWithBack(id view) { return is(view, "WKWebView") && M0(BOOL, view, "canGoBack"); }

static int isSwipedWeb(id view) {
  return isWebWithBack(view) && M0(BOOL, view, "allowsBackForwardNavigationGestures");
}

// Compose Multiplatform turns its recognizer for the left edge on while something in the app
// handles back.
static int hasComposeBack(id view) {
  id all = M0(id, view, "gestureRecognizers");
  for (long i = 0; i < count(all); i++) {
    id g = at(all, i);
    if (is(g, "CMPScreenEdgePanGestureRecognizer") && M0(BOOL, g, "isEnabled") &&
        (M0(unsigned long, g, "edges") & 2 /*UIRectEdgeLeft*/)) return 1;
  }
  return 0;
}

// The alert's cancel button. One without a cancel button stays: it wants an answer.
static void cancelAlert(id alert) {
  id actions = M0(id, alert, "actions");
  for (long i = 0; i < count(actions); i++) {
    id action = at(actions, i);
    if (M0(long, action, "style") != 1 /*UIAlertActionStyleCancel*/) continue;
    if (can(alert, "_dismissAnimated:triggeringAction:")) {
      M2(void, alert, "_dismissAnimated:triggeringAction:", BOOL, 1, id, action);
      return;
    }
    struct { void *isa; int flags, reserved; void (*invoke)(void *, id); } *handler = get(action, "handler");
    M2(void, M0(id, alert, "presentingViewController"), "dismissViewControllerAnimated:completion:", BOOL, 1, id, 0);
    if (handler) handler->invoke(handler, action);
    return;
  }
}

static void pop(id nav) {
  id search = activeSearch(nav);
  if (search) {
    M1(void, search, "setActive:", BOOL, 0);
    return;
  }
  // A screen the app lets nobody leave: no back button, and no swipe.
  id gesture = M0(id, nav, "interactivePopGestureRecognizer");
  id item = M0(id, M0(id, nav, "topViewController"), "navigationItem");
  if (gesture && !M0(BOOL, gesture, "isEnabled") && M0(BOOL, item, "hidesBackButton")) return;
  M1(id, nav, "popViewControllerAnimated:", BOOL, 1);
}

// As a swipe down on a sheet: the app may refuse it, and is told of it.
static void dismiss(id vc) {
  if (M0(BOOL, vc, "isModalInPresentation")) return;
  id presentation = M0(id, vc, "presentationController"), delegate = M0(id, presentation, "delegate");
  if (can(delegate, "presentationControllerShouldDismiss:") &&
      !M1(BOOL, delegate, "presentationControllerShouldDismiss:", id, presentation)) {
    if (can(delegate, "presentationControllerDidAttemptToDismiss:"))
      M1(void, delegate, "presentationControllerDidAttemptToDismiss:", id, presentation);
    return;
  }
  if (can(delegate, "presentationControllerWillDismiss:"))
    M1(void, delegate, "presentationControllerWillDismiss:", id, presentation);
  M2(void, M0(id, vc, "presentingViewController"), "dismissViewControllerAnimated:completion:", BOOL, 1, id, 0);
  if (can(delegate, "presentationControllerDidDismiss:"))
    M1(void, delegate, "presentationControllerDidDismiss:", id, presentation);
}

// UIKit's and SwiftUI's own steps.
static const char *goNative(id root, id top) {
  id nav = findController(top, hasBack, 0);
  if (nav) {
    pop(nav);
    return kDone;
  }
  if (top != root) {
    dismiss(top);
    return kDone;
  }
  id web = findView(M0(id, top, "view"), isWebWithBack, 0);
  if (web) {
    M0(id, web, "goBack");
    return kDone;
  }
  return kNone;
}

// Flutter. popRoute goes to the app's Dart code, which says nothing when it had a route to pop,
// and calls SystemNavigator.pop when it had none. So a back is done when that call has not come
// for kFlutterMs.
enum { kFlutterMs = 400 };
static long g_flutter;  // the back that waits for it, or 0
static void (*g_popSystemNavigator)(id, SEL, BOOL);

static id appWindow(void) {
  id app = M0(id, getClass("UIApplication"), "sharedApplication");
  return app ? keyWindow(app) : 0;
}

static void popSystemNavigator(id self, SEL cmd, BOOL animated) {
  if (!g_flutter) {  // the app's own call
    g_popSystemNavigator(self, cmd, animated);
    return;
  }
  g_flutter = 0;
  id window = appWindow(), root = window ? M0(id, window, "rootViewController") : 0;
  notify_post(root ? goNative(root, topOf(root)) : kNone);
}

static void flutterTook(void *arg) {
  if (g_flutter != (long)arg) return;
  g_flutter = 0;
  notify_post(kDone);
}

static int askFlutter(id vc) {
  if (!g_popSystemNavigator) {
    id c = getClass("FlutterPlatformPlugin");
    id method = c ? instanceMethod(c, selector("popSystemNavigator:")) : 0;
    if (!method) return 0;
    g_popSystemNavigator = (void (*)(id, SEL, BOOL))setImplementation(method, popSystemNavigator);
  }
  static long backs;
  g_flutter = ++backs;
  M0(void, vc, "popRoute");
  dispatch_after_f(dispatch_time(0, kFlutterMs * 1000000L), _dispatch_main_q, (void *)g_flutter, flutterTook);
  return 1;
}

// The answer, or 0 when it comes later.
static const char *goBack(void) {
  id window = appWindow(), root = window ? M0(id, window, "rootViewController") : 0;
  if (!root) return kNone;
  if (g_keyboard && M1(BOOL, window, "endEditing:", BOOL, 1)) {
    g_keyboard = 0;
    return kDone;
  }
  id top = topOf(root);
  if (M0(BOOL, top, "isBeingPresented") || M0(id, top, "transitionCoordinator")) return kDone;  // on its way
  if (is(top, "UIAlertController")) {
    cancelAlert(top);
    return kDone;
  }
  id in = top == root ? window : M0(id, top, "view");
  id web = findView(in, isSwipedWeb, 0);
  if (web) {
    M0(id, web, "goBack");
    return kDone;
  }
  id flutter = findController(top, isFlutter, 0);
  if (flutter && askFlutter(flutter)) return 0;
  if (findView(in, hasComposeBack, 0)) return kSwipe;
  return goNative(root, top);
}

static long nowMs(void) {
  struct { long sec; int usec; } tv;
  gettimeofday(&tv, 0);
  return tv.sec * 1000 + tv.usec / 1000;
}

// arg: when the back was asked for. One that reaches a busy app late is dropped: ipa-board has
// answered it (its kBackMs), and Android has left the app.
enum { kLateMs = 1000 };
static void asked(void *arg) {
  if (nowMs() - (long)arg > kLateMs) return;
  id app = getClass("UIApplication") ? M0(id, getClass("UIApplication"), "sharedApplication") : 0;
  if (!app || M0(long, app, "applicationState") == 2 /*background*/ || g_flutter) return;
  const char *answer = goBack();
  if (answer) notify_post(answer);
}

static void observe(const char *name, BOOL shows) {
  id center = M0(id, getClass("NSNotificationCenter"), "defaultCenter");
  id text = M1(id, getClass("NSString"), "stringWithUTF8String:", const char *, name);
  ((id(*)(id, SEL, id, id, id, id))msgSend)(center, selector("addObserverForName:object:queue:usingBlock:"), text, 0, 0,
                                            (id)^(id note) { (void)note, g_keyboard = shows; });
}

// On the main queue, once the app runs.
// The state of kTurns: the mask of UIInterfaceOrientation's the app's front screen supports. UIKit
// tells the system app only of an app whose picture the system turns; this one turns its own. arg: unused.
static const char kTurns[] = "ma7moud3ly.ipaengine.turns";
static void sayTurns(void *arg) {
  (void)arg;
  static int token;
  static unsigned long said;
  id app = M0(id, getClass("UIApplication"), "sharedApplication"), window = app ? keyWindow(app) : 0;
  id scene = window ? M0(id, window, "windowScene") : 0;
  if (!can(scene, "_currentlySupportedInterfaceOrientations")) return;
  unsigned long mask = M0(unsigned long, scene, "_currentlySupportedInterfaceOrientations");
  if (!mask || mask == said || (!said && notify_register_check(kTurns, &token))) return;
  said = mask;
  notify_set_state(token, mask);
  notify_post(kTurns);
}

// -[UIWindow _updateOrientationPreferencesAnimated:], which UIKit calls when a screen comes or
// goes or changes what it supports: at once, and when an animation has ended.
static void (*g_updateTurns)(id, SEL, BOOL);
static void turnsChanged(id self, SEL cmd, BOOL animated) {
  g_updateTurns(self, cmd, animated);
  dispatch_after_f(dispatch_time(0, 20 * 1000000L), _dispatch_main_q, 0, sayTurns);
  dispatch_after_f(dispatch_time(0, 700 * 1000000L), _dispatch_main_q, 0, sayTurns);
}

static void answerNotifications(void);
static void takePickers(void);
static void shareClipboard(void);
static void start(void *arg) {
  (void)arg;
  takePickers();
  answerNotifications();  // for an app that loads UserNotifications as it starts
  if (!getClass("UIApplication") || !getClass("NSNotificationCenter")) return;
  observe("UIKeyboardWillShowNotification", 1);
  observe("UIKeyboardWillHideNotification", 0);
  id window = getClass("UIWindow");
  id method = window ? instanceMethod(window, selector("_updateOrientationPreferencesAnimated:")) : 0;
  if (method) {
    g_updateTurns = (void (*)(id, SEL, BOOL))implementation(method);
    setImplementation(method, turnsChanged);
  }
  dispatch_after_f(dispatch_time(0, 700 * 1000000L), _dispatch_main_q, 0, sayTurns);
  int token;
  notify_register_dispatch(kAsk, &token, dispatch_get_global_queue(0, 0), ^(int t) {
    (void)t, dispatch_after_f(dispatch_time(0, 0), _dispatch_main_q, (void *)nowMs(), asked);
  });
  shareClipboard();
}

// Links the app opens outside itself: a web page, a phone number, a mail. On an iPhone Safari, Phone
// or Mail, or the app of that site, takes them; here there is none of these, and the app got an
// error. Android opens them instead: the link goes into kLink, and AppLink.java takes it from there.
// Other links, such as another app's own scheme, stay iOS's.
static const char kLink[] = "/private/var/idroid/open-link";
static const char *const kLinkSchemes[] = {"http", "https", "mailto", "tel", "sms"};  // AppLink.java's
static BOOL (*g_canOpen)(id, SEL, id);
static BOOL (*g_openOld)(id, SEL, id);
static void (*g_open)(id, SEL, id, id, id), (*g_openInScene)(id, SEL, id, id, id);

static id string(const char *s) { return M1(id, getClass("NSString"), "stringWithUTF8String:", const char *, s); }

static int isLink(id url) {
  id scheme = is(url, "NSURL") ? M0(id, url, "scheme") : 0;
  for (unsigned i = 0; scheme && i < sizeof kLinkSchemes / sizeof *kLinkSchemes; i++)
    if (M1(long, scheme, "caseInsensitiveCompare:", id, string(kLinkSchemes[i])) == 0) return 1;
  return 0;
}

static int sendLink(id url) {
  id text = isLink(url) ? M0(id, url, "absoluteString") : 0;
  return text && ((BOOL(*)(id, SEL, id, BOOL, unsigned long, id))msgSend)(
                     text, selector("writeToFile:atomically:encoding:error:"), string(kLink), 1, 4 /*UTF-8*/, 0);
}

static void tellOpened(void *block) {
  ((void (^)(BOOL))block)(1);
  M0(void, block, "release");
}

static void opened(id completion) {
  if (completion) dispatch_after_f(dispatch_time(0, 0), _dispatch_main_q, M0(id, completion, "copy"), tellOpened);
}

// -[UIApplication canOpenURL:]
static BOOL canOpenLink(id self, SEL cmd, id url) { return isLink(url) || g_canOpen(self, cmd, url); }

// -[UIApplication openURL:]
static BOOL openLinkOld(id self, SEL cmd, id url) { return sendLink(url) || g_openOld(self, cmd, url); }

// -[UIApplication openURL:options:completionHandler:]. With UniversalLinksOnly the app asks for the
// site's own iOS app and nothing else.
static void openLink(id self, SEL cmd, id url, id options, id completion) {
  id only = options ? M1(id, options, "objectForKey:", id, string("UIApplicationOpenURLOptionUniversalLinksOnly")) : 0;
  if ((can(only, "boolValue") && M0(BOOL, only, "boolValue")) || !sendLink(url)) g_open(self, cmd, url, options, completion);
  else opened(completion);
}

// -[UIScene openURL:options:completionHandler:]
static void openLinkInScene(id self, SEL cmd, id url, id options, id completion) {
  if ((can(options, "universalLinksOnly") && M0(BOOL, options, "universalLinksOnly")) || !sendLink(url))
    g_openInScene(self, cmd, url, options, completion);
  else opened(completion);
}

// Puts `with` in the place of the method; what was there, or 0.
static void *replace(const char *cls, const char *name, void *with) {
  id c = getClass(cls), method = c ? instanceMethod(c, selector(name)) : 0;
  return method ? setImplementation(method, with) : 0;
}

static void takeLinks(void) {
  g_canOpen = (BOOL (*)(id, SEL, id))replace("UIApplication", "canOpenURL:", canOpenLink);
  g_openOld = (BOOL (*)(id, SEL, id))replace("UIApplication", "openURL:", openLinkOld);
  g_open = (void (*)(id, SEL, id, id, id))replace("UIApplication", "openURL:options:completionHandler:", openLink);
  g_openInScene = (void (*)(id, SEL, id, id, id))replace("UIScene", "openURL:options:completionHandler:", openLinkInScene);
}

// Pickers. iOS's own run in other processes that are off here, over a photo library that is empty.
// So the app's picker comes on screen as it does on an iPhone, but unseen, and Android's opens over
// it: the request goes into kPick, and AppPicker.java, which describes these files, copies what the
// user picks into kPickedDir and writes kPicked. The app's delegate then gets it from the app's own
// picker, which the app closes as always.
// Left to iOS: the camera, and a picker for folders.
#define PICK_DIR "/private/var/idroid/"
static const char kPick[] = PICK_DIR "pick", kPicked[] = PICK_DIR "pick-answer", kPickedDir[] = PICK_DIR "picked/";
// Names in the app's own tmp for what was picked. A photo goes when the app starts again; a file
// stays, as the app may keep its place.
static const char kPhoto[] = "ipa-photo-", kFile[] = "ipa-file-";
enum { kPickMs = 300 };
enum { kNoPicker, kPhotos /*PHPicker*/, kImage /*UIImagePicker*/, kFiles, kSave };
static id g_picker;  // the one that waits for Android, retained
static int g_pickerKind;
static long g_pickId;
static void (*g_appeared)(id, SEL, BOOL);
static void (*g_present)(id, SEL, id, BOOL, id);
static BOOL (*g_delays)(id, SEL);
static void (*g_setUpImage)(id, SEL, id);
static void (*g_filesLoaded)(id, SEL), (*g_loaded)(id, SEL);
static void (*g_filesAppear)(id, SEL, BOOL), (*g_appear)(id, SEL, BOOL);

static id add(id text, const char *s) { return M1(id, text, "stringByAppendingString:", id, string(s)); }
static id addNumber(id text, long n) {
  return M1(id, text, "stringByAppendingString:", id, M0(id, M1(id, getClass("NSNumber"), "numberWithLong:", long, n), "stringValue"));
}
static id inPath(id dir, id name) { return M1(id, dir, "stringByAppendingPathComponent:", id, name); }
static id files(void) { return M0(id, getClass("NSFileManager"), "defaultManager"); }
static BOOL moveFile(const char *how, id from, id to) {
  return ((BOOL(*)(id, SEL, id, id, id *))msgSend)(files(), selector(how), from, to, 0);
}
static BOOL makeDir(id path) {
  return ((BOOL(*)(id, SEL, id, BOOL, id, id *))msgSend)(
      files(), selector("createDirectoryAtPath:withIntermediateDirectories:attributes:error:"), path, 1, 0, 0);
}
static void removeFile(id path) { M2(BOOL, files(), "removeItemAtPath:error:", id, path, id *, 0); }
static id tmpDir(void) {
  id (*tmp)(void) = (id (*)(void))dlsym(RTLD_DEFAULT, "NSTemporaryDirectory");
  return tmp ? tmp() : string("/private/var/tmp");
}

// A UTType of the identifier, or 0. t: an identifier or a UTType.
static id typeOf(id t) {
  return is(t, "UTType") ? t : getClass("UTType") ? M1(id, getClass("UTType"), "typeWithIdentifier:", id, t) : 0;
}
static int isOf(id type, const char *identifier) {
  id base = type ? typeOf(string(identifier)) : 0;
  return base && M1(BOOL, type, "conformsToType:", id, base);
}

static int wantsFolder(id types) {
  for (long i = 0; i < count(types); i++) if (isOf(typeOf(at(types, i)), "public.folder")) return 1;
  return 0;
}

// Android's names for the types. Only those that are the same on both sides: with any other type, all
// files can be picked.
static id mimeTypes(id types) {
  static const char *const known[][2] = {{"public.image", "image/*"}, {"public.movie", "video/*"},
                                         {"public.audio", "audio/*"}, {"com.adobe.pdf", "application/pdf"}};
  id all = 0;
  for (long i = 0; i < count(types); i++) {
    id type = typeOf(at(types, i));
    const char *mime = 0;
    for (int k = 0; k < 4 && !mime; k++) if (isOf(type, known[k][0])) mime = known[k][1];
    if (!mime) return string("*/*");
    all = all ? add(add(all, " "), mime) : string(mime);
  }
  return all ? all : string("*/*");
}

// photos, videos or media, by a PHPickerFilter.
static const char *photoKind(id filter) {
  id f = getClass("PHPickerFilter");
  if (!filter || !f) return "media";
  static const char *const one[] = {"imagesFilter", "livePhotosFilter", "screenshotsFilter", "panoramasFilter",
                                    "depthEffectPhotosFilter", "burstsFilter"};
  static const char *const film[] = {"videosFilter", "slomoVideosFilter", "timelapseVideosFilter",
                                     "screenRecordingsFilter", "cinematicVideosFilter"};
  for (int i = 0; i < 6; i++) if (can(f, one[i]) && M1(BOOL, filter, "isEqual:", id, M0(id, f, one[i]))) return "photos";
  for (int i = 0; i < 5; i++) if (can(f, film[i]) && M1(BOOL, filter, "isEqual:", id, M0(id, f, film[i]))) return "videos";
  // Any of these: what apps ask for as "images".
  id images = M0(id, f, "imagesFilter"), live = M0(id, f, "livePhotosFilter");
  id sets[] = {M1(id, getClass("NSArray"), "arrayWithObject:", id, images),
               M1(id, M1(id, getClass("NSArray"), "arrayWithObject:", id, images), "arrayByAddingObject:", id, live),
               M1(id, M1(id, getClass("NSArray"), "arrayWithObject:", id, live), "arrayByAddingObject:", id, images)};
  for (int i = 0; i < 3; i++)
    if (M1(BOOL, filter, "isEqual:", id, M1(id, f, "anyFilterMatchingSubfilters:", id, sets[i]))) return "photos";
  return "media";
}

static const char *imageKind(id mediaTypes) {
  int photo = 0, film = 0;
  for (long i = 0; i < count(mediaTypes); i++) {
    id type = typeOf(at(mediaTypes, i));
    if (isOf(type, "public.image") || isOf(type, "com.apple.live-photo")) photo = 1;
    if (isOf(type, "public.audiovisual-content")) film = 1;
  }
  return film ? photo ? "media" : "videos" : "photos";
}

// Which picker vc is, if Android's takes its place.
static int pickerKind(id vc) {
  if (is(vc, "PHPickerViewController")) return kPhotos;
  if (is(vc, "UIImagePickerController")) return M0(long, vc, "sourceType") == 1 /*the camera*/ ? kNoPicker : kImage;
  if (!is(vc, "UIDocumentPickerViewController") || !can(vc, "_callDelegateWithSelectedURLsAndDismiss:")) return kNoPicker;
  if (M0(unsigned long, vc, "documentPickerMode") < 2) return wantsFolder(M0(id, vc, "documentTypes")) ? kNoPicker : kFiles;
  id urls = M0(id, vc, "uploadURLs");
  for (long i = 0; i < count(urls); i++) {
    BOOL folder = 0, there = M2(BOOL, files(), "fileExistsAtPath:isDirectory:", id, M0(id, at(urls, i), "path"), BOOL *, &folder);
    if (!there || folder) return kNoPicker;
  }
  return count(urls) ? kSave : kNoPicker;
}

static id pickedDir(void) { return addNumber(string(kPickedDir), g_pickId); }

// Copies of the files to save, where Android reads them.
static int putToSave(id urls) {
  for (long i = 0; i < count(urls); i++) {
    id dir = addNumber(add(pickedDir(), "/save/"), i), from = M0(id, at(urls, i), "path");
    if (!makeDir(dir) || !moveFile("copyItemAtPath:toPath:error:", from, inPath(dir, M0(id, from, "lastPathComponent")))) return 0;
  }
  return 1;
}

static void waitForAndroid(void *arg);
// Says whether Android was asked.
static int askAndroid(id vc, int kind) {
  const char *what = "files";
  long most = 1;
  id types = 0;
  g_pickId = nowMs();
  if (kind == kPhotos) {
    id c = M0(id, vc, "configuration");
    what = photoKind(M0(id, c, "filter"));
    most = M0(long, c, "selectionLimit");
  } else if (kind == kImage) {
    what = imageKind(M0(id, vc, "mediaTypes"));
  } else if (kind == kFiles) {
    types = mimeTypes(M0(id, vc, "documentTypes"));
    most = !M0(BOOL, vc, "allowsMultipleSelection");
  } else {
    what = "save";
    if (!putToSave(M0(id, vc, "uploadURLs"))) return 0;
  }
  id text = add(add(add(addNumber(string(""), g_pickId), "\n"), what), "\n");
  text = add(addNumber(text, most), "\n");
  if (types) text = add(M1(id, text, "stringByAppendingString:", id, types), "\n");
  removeFile(string(kPicked));
  if (!((BOOL(*)(id, SEL, id, BOOL, unsigned long, id))msgSend)(
          text, selector("writeToFile:atomically:encoding:error:"), string(kPick), 1, 4 /*UTF-8*/, 0)) return 0;
  g_picker = M0(id, vc, "retain");
  g_pickerKind = kind;
  dispatch_after_f(dispatch_time(0, kPickMs * 1000000L), _dispatch_main_q, (void *)g_pickId, waitForAndroid);
  return 1;
}

// The URL gets an access of its own, as iOS's picker gives: many apps give up on a file whose
// startAccessingSecurityScopedResource says no.
static void giveAccess(id url, id path) {
  char *(*issue)(const char *, const char *, unsigned) =
      (char *(*)(const char *, const char *, unsigned))dlsym(RTLD_DEFAULT, "sandbox_extension_issue_file");
  void (*attach)(id, id) = (void (*)(id, id))dlsym(RTLD_DEFAULT, "_CFURLAttachSecurityScopeToFileURL");
  char *token = issue && attach ? issue("com.apple.app-sandbox.read-write", M0(const char *, path, "fileSystemRepresentation"), 0) : 0;
  unsigned long n = 0;
  while (token && token[n]) n++;
  if (n) attach(url, M2(id, getClass("NSData"), "dataWithBytes:length:", const void *, token, unsigned long, n + 1));
}

// Moves what was picked into the app's tmp. NSURLs, in the user's order.
static id takePicked(id lines) {
  id urls = M0(id, getClass("NSMutableArray"), "array");
  id prefix = add(addNumber(add(tmpDir(), g_pickerKind == kFiles ? kFile : kPhoto), g_pickId), "-");
  for (long i = 1; i < count(lines); i++) {
    id path = at(lines, i);
    if (!M0(long, path, "length")) continue;
    id dir = addNumber(prefix, i), to = inPath(dir, M0(id, path, "lastPathComponent"));
    if (!makeDir(dir) || !moveFile("moveItemAtPath:toPath:error:", path, to)) continue;
    id url = M1(id, getClass("NSURL"), "fileURLWithPath:", id, to);
    if (g_pickerKind == kFiles) giveAccess(url, to);
    M1(void, urls, "addObject:", id, url);
  }
  removeFile(pickedDir());
  return urls;
}

static void givePhotos(id picker, id urls) {
  id delegate = M0(id, picker, "delegate"), results = M0(id, getClass("NSMutableArray"), "array");
  for (long i = 0; i < count(urls); i++) {
    id url = at(urls, i), item = M1(id, M0(id, getClass("NSItemProvider"), "alloc"), "initWithContentsOfURL:", id, url);
    if (!item) continue;
    M1(void, item, "setSuggestedName:", id, M0(id, M0(id, url, "lastPathComponent"), "stringByDeletingPathExtension"));
    id result = M2(id, M0(id, getClass("PHPickerResult"), "alloc"), "_initWithItemProvider:itemIdentifier:", id, item, id, 0);
    if (result) M1(void, results, "addObject:", id, result);
    M0(void, result, "release");
    M0(void, item, "release");
  }
  if (can(delegate, "picker:didFinishPicking:")) M2(void, delegate, "picker:didFinishPicking:", id, picker, id, results);
}

static void put(id info, const char *key, id value) {
  id *name = (id *)dlsym(RTLD_DEFAULT, key);
  if (name && value) M2(void, info, "setObject:forKey:", id, value, id, *name);
}

static void giveImage(id picker, id urls) {
  id delegate = M0(id, picker, "delegate"), url = count(urls) ? at(urls, 0) : 0;
  id type = url ? M1(id, getClass("UTType"), "typeWithFilenameExtension:", id, M0(id, url, "pathExtension")) : 0;
  id image = url && !isOf(type, "public.audiovisual-content")
                 ? M1(id, getClass("UIImage"), "imageWithContentsOfFile:", id, M0(id, url, "path")) : 0;
  if (image || (url && isOf(type, "public.audiovisual-content"))) {
    id info = M0(id, getClass("NSMutableDictionary"), "dictionary");
    put(info, "UIImagePickerControllerMediaType", string(image ? "public.image" : "public.movie"));
    put(info, "UIImagePickerControllerOriginalImage", image);
    if (M0(BOOL, picker, "allowsEditing")) put(info, "UIImagePickerControllerEditedImage", image);  // as it is: not cropped
    put(info, image ? "UIImagePickerControllerImageURL" : "UIImagePickerControllerMediaURL", url);
    if (can(delegate, "imagePickerController:didFinishPickingMediaWithInfo:")) {
      M2(void, delegate, "imagePickerController:didFinishPickingMediaWithInfo:", id, picker, id, info);
      return;
    }
  }
  if (can(delegate, "imagePickerControllerDidCancel:")) M1(void, delegate, "imagePickerControllerDidCancel:", id, picker);
  else M2(void, picker, "dismissViewControllerAnimated:completion:", BOOL, 0, id, 0);
}

static void giveFiles(id picker, id urls) {
  if (count(urls)) M1(void, picker, "_callDelegateWithSelectedURLsAndDismiss:", id, urls);
  else M0(void, picker, "_didTapCancel");
}

static int onScreen(id vc) { return M0(BOOL, vc, "isViewLoaded") && M0(id, M0(id, vc, "view"), "window"); }

// arg: the number of the request it waits for.
static void waitForAndroid(void *arg) {
  if ((long)arg != g_pickId || !g_picker) return;
  id text = ((id(*)(id, SEL, id, unsigned long, id *))msgSend)(
      getClass("NSString"), selector("stringWithContentsOfFile:encoding:error:"), string(kPicked), 4 /*UTF-8*/, 0);
  id lines = text ? M1(id, text, "componentsSeparatedByString:", id, string("\n")) : 0;
  if (!count(lines) || M0(long, at(lines, 0), "longLongValue") != g_pickId) {
    dispatch_after_f(dispatch_time(0, kPickMs * 1000000L), _dispatch_main_q, arg, waitForAndroid);
    return;
  }
  removeFile(string(kPicked));
  id picker = g_picker, urls = 0;
  g_picker = 0;
  if (g_pickerKind != kSave) urls = takePicked(lines);
  else if (count(lines) > 1 && M0(long, at(lines, 1), "length")) urls = M0(id, picker, "uploadURLs");
  if (!onScreen(picker)) {}  // the app has closed it meanwhile
  else if (g_pickerKind == kPhotos) givePhotos(picker, urls);
  else if (g_pickerKind == kImage) giveImage(picker, urls);
  else giveFiles(picker, urls);
  M0(void, picker, "release");
}

// -[UIViewController viewDidAppear:]. Not where the app presents a picker: some put it inside a
// screen of their own.
static void pickerAppeared(id self, SEL cmd, BOOL animated) {
  g_appeared(self, cmd, animated);
  int kind = pickerKind(self);
  if (kind == kNoPicker) return;
  M1(void, M0(id, self, "view"), "setAlpha:", double, 0);
  if (g_picker && (g_picker == self || onScreen(g_picker))) return;
  if (g_picker) M0(void, g_picker, "release");
  g_picker = 0;
  if (!askAndroid(self, kind)) M1(void, M0(id, self, "view"), "setAlpha:", double, 1);  // iOS's own, then
}

// -[UIViewController presentViewController:animated:completion:]: a picker comes without a sheet
// and at once, as it is not seen.
static void present(id self, SEL cmd, id vc, BOOL animated, id completion) {
  if (pickerKind(vc) != kNoPicker) {
    M1(void, vc, "setModalPresentationStyle:", long, 5 /*over the full screen*/);
    M1(void, M0(id, vc, "view"), "setAlpha:", double, 0);
    animated = 0;
  }
  g_present(self, cmd, vc, animated, completion);
}

// -[UIImagePickerController _shouldDelayPresentation], _setupControllersForCurrentSourceTypeWithCompletion:
// It comes on screen only once the photo library's extension answers, which is not there.
static BOOL delays(id self, SEL cmd) { return pickerKind(self) == kNoPicker && g_delays(self, cmd); }
static void setUpImage(id self, SEL cmd, id completion) {
  if (pickerKind(self) == kNoPicker) g_setUpImage(self, cmd, completion);
}

// -[UIDocumentPickerViewController viewDidLoad], viewWillAppear:. They set up iOS's file browser, and
// wait seconds for its services. Without it they do what any screen's do.
static void filesLoaded(id self, SEL cmd) { (pickerKind(self) == kNoPicker ? g_filesLoaded : g_loaded)(self, cmd); }
static void filesAppear(id self, SEL cmd, BOOL animated) {
  (pickerKind(self) == kNoPicker ? g_filesAppear : g_appear)(self, cmd, animated);
}

static void takePickers(void) {
  g_present = (void (*)(id, SEL, id, BOOL, id))replace("UIViewController", "presentViewController:animated:completion:", present);
  g_appeared = (void (*)(id, SEL, BOOL))replace("UIViewController", "viewDidAppear:", pickerAppeared);
  g_delays = (BOOL (*)(id, SEL))replace("UIImagePickerController", "_shouldDelayPresentation", delays);
  g_setUpImage = (void (*)(id, SEL, id))replace("UIImagePickerController", "_setupControllersForCurrentSourceTypeWithCompletion:", setUpImage);
  id screen = getClass("UIViewController");
  g_loaded = (void (*)(id, SEL))implementation(instanceMethod(screen, selector("viewDidLoad")));
  g_appear = (void (*)(id, SEL, BOOL))implementation(instanceMethod(screen, selector("viewWillAppear:")));
  g_filesLoaded = (void (*)(id, SEL))replace("UIDocumentPickerViewController", "viewDidLoad", filesLoaded);
  g_filesAppear = (void (*)(id, SEL, BOOL))replace("UIDocumentPickerViewController", "viewWillAppear:", filesAppear);
  id all = M2(id, files(), "contentsOfDirectoryAtPath:error:", id, tmpDir(), id *, 0);
  for (long i = 0; i < count(all); i++)
    if (M1(BOOL, at(all, i), "hasPrefix:", id, string(kPhoto))) removeFile(inPath(tmpDir(), at(all, i)));
}

static id (*g_infoValue)(id, SEL, id);

static int same(const char *a, const char *b) {
  while (*a && *a == *b) ++a, ++b;
  return *a == *b;
}

// -[NSBundle objectForInfoDictionaryKey:]: Flutter draws in 8-bit colour, as the screen is, unless
// the app's own Info.plist chooses. Wide colour takes twice the memory for each pixel.
static id infoValue(id self, SEL cmd, id key) {
  id value = g_infoValue(self, cmd, key);
  if (value || !key) return value;
  const char *name = M0(const char *, key, "UTF8String");
  if (!name || !same(name, "FLTEnableWideGamut")) return 0;
  return M1(id, getClass("NSNumber"), "numberWithBool:", BOOL, 0);
}

// May the app send notifications? iOS's usernotificationsd passes that request to SpringBoard, which
// asks and keeps the answer. Neither runs in app mode: the app would get an error, and one that
// waits for an answer would stay on that screen. So these two methods of UNUserNotificationCenter
// are answered here, with an alert in the app. The app's own defaults keep a yes; a no is kept
// until the app ends, as there is no Settings app to change it in.
// Notifications themselves are not shown: this is the question only.
enum { kUnasked = 0, kDenied = 1, kAuthorized = 2, kProvisional = 3 };  // UNAuthorizationStatus
enum { kAskAgainMs = 500, kProvisionalOption = 1 << 6 };
static const char kAllowed[] = "ma7moud3ly.ipaengine.notifications";
static BOOL g_denied, g_asking;
static id g_askers;  // the requests that wait for the answer: completion blocks. Main queue
static id g_askWindow, g_lastWindow;
static id g_settings[4];  // one for each status
static Class (*allocateClassPair)(Class, const char *, unsigned long);
static void (*registerClassPair)(Class);
static BOOL (*addMethod)(Class, SEL, void *, const char *);

static id text(const char *s) { return M1(id, getClass("NSString"), "stringWithUTF8String:", const char *, s); }
static id defaults(void) { return M0(id, getClass("NSUserDefaults"), "standardUserDefaults"); }

static long notificationStatus(void) {
  if (g_denied) return kDenied;
  long kept = M1(long, defaults(), "integerForKey:", id, text(kAllowed));
  return kept == kAuthorized || kept == kProvisional ? kept : kUnasked;
}

// UNNotificationSettings has no public way to make one: a subclass answers for each status.
static long settingsStatus(id self, SEL cmd) {
  (void)cmd;
  for (long i = 0; i < 4; i++) if (g_settings[i] == self) return i;
  return kUnasked;
}
// UNNotificationSetting: 0 not supported, 1 disabled, 2 enabled.
static long settingsOne(id self, SEL cmd) {
  long status = settingsStatus(self, cmd);
  return status == kAuthorized ? 2 : status == kUnasked ? 0 : 1;
}
static long settingsCenter(id self, SEL cmd) {
  return settingsStatus(self, cmd) == kProvisional ? 2 : settingsOne(self, cmd);
}
static long settingsStyle(id self, SEL cmd) { return settingsStatus(self, cmd) == kAuthorized; }  // a banner
static id settingsCopy(id self, SEL cmd, void *zone) { return (void)cmd, (void)zone, M0(id, self, "retain"); }
static BOOL settingsEqual(id self, SEL cmd, id other) { return (void)cmd, self == other; }

static int makeSettings(void) {
  Class base = getClass("UNNotificationSettings");
  Class cls = base ? allocateClassPair(base, "IPANotificationSettings", 0) : 0;
  if (!cls) return 0;
  addMethod(cls, selector("authorizationStatus"), (void *)settingsStatus, "q@:");
  addMethod(cls, selector("alertSetting"), (void *)settingsOne, "q@:");
  addMethod(cls, selector("soundSetting"), (void *)settingsOne, "q@:");
  addMethod(cls, selector("badgeSetting"), (void *)settingsOne, "q@:");
  addMethod(cls, selector("lockScreenSetting"), (void *)settingsOne, "q@:");
  addMethod(cls, selector("notificationCenterSetting"), (void *)settingsCenter, "q@:");
  addMethod(cls, selector("alertStyle"), (void *)settingsStyle, "q@:");
  addMethod(cls, selector("copyWithZone:"), (void *)settingsCopy, "@@:^v");
  addMethod(cls, selector("isEqual:"), (void *)settingsEqual, "B@:@");
  registerClassPair(cls);
  for (int i = 0; i < 4; i++) if (!(g_settings[i] = M0(id, cls, "alloc"))) return 0;
  return 1;
}

// The completion blocks run off the main thread, as iOS's do. block: retained by its caller.
static void tellYes(void *block) {
  ((void (^)(BOOL, id))block)(1, 0);
  M0(void, block, "release");
}
static void tellNo(void *block) {
  ((void (^)(BOOL, id))block)(0, 0);
  M0(void, block, "release");
}
static void tellSettings(void *block) {
  ((void (^)(id))block)(g_settings[notificationStatus()]);
  M0(void, block, "release");
}
static void later(void *arg, void (*fn)(void *)) { dispatch_after_f(dispatch_time(0, 0), dispatch_get_global_queue(0, 0), arg, fn); }

static void answered(BOOL yes) {
  if (yes) M2(void, defaults(), "setInteger:forKey:", long, kAuthorized, id, text(kAllowed));
  else g_denied = 1;
  if (g_askWindow) {
    M1(void, g_askWindow, "setHidden:", BOOL, 1);
    M0(void, g_askWindow, "release");
    if (g_lastWindow) {
      M0(void, g_lastWindow, "makeKeyWindow");
      M0(void, g_lastWindow, "release");
    }
    g_askWindow = g_lastWindow = 0;
  }
  g_asking = 0;
  for (long i = 0; i < count(g_askers); i++) later(M0(id, at(g_askers, i), "retain"), yes ? tellYes : tellNo);
  M0(void, g_askers, "removeAllObjects");
}

// The question's words in the app's language.
static const struct { const char *language, *title, *message, *no, *yes; } kWords[] = {
    {"en", "“%@” Would Like to Send You Notifications", "Notifications may include alerts, sounds, and icon badges.",
     "Don’t Allow", "Allow"},
    {"pt", "“%@” Deseja Enviar Notificações", "As notificações podem incluir alertas, sons e avisos nos ícones.",
     "Não Permitir", "Permitir"},
};

static id appName(void) {
  id bundle = M0(id, getClass("NSBundle"), "mainBundle");
  id name = M1(id, bundle, "objectForInfoDictionaryKey:", id, text("CFBundleDisplayName"));
  if (!name) name = M1(id, bundle, "objectForInfoDictionaryKey:", id, text("CFBundleName"));
  return name ? name : text("App");
}

// Shows the alert in a window of its own, once the app is in front. arg: unused.
static void showQuestion(void *arg) {
  (void)arg;
  id app = M0(id, getClass("UIApplication"), "sharedApplication"), scene = 0;
  id scenes = app ? M0(id, M0(id, app, "connectedScenes"), "allObjects") : 0;
  for (long i = 0; i < count(scenes) && !scene; i++)
    if (is(at(scenes, i), "UIWindowScene") && M0(long, at(scenes, i), "activationState") == 0 /*in front*/)
      scene = at(scenes, i);
  if (!scene) {
    dispatch_after_f(dispatch_time(0, kAskAgainMs * 1000000L), _dispatch_main_q, 0, showQuestion);
    return;
  }
  int w = 0;
  id languages = M0(id, M0(id, getClass("NSBundle"), "mainBundle"), "preferredLocalizations");
  for (int i = 1; i < (int)(sizeof kWords / sizeof *kWords) && count(languages); i++)
    if (M1(BOOL, at(languages, 0), "hasPrefix:", id, text(kWords[i].language))) w = i;
  id title = M2(id, text(kWords[w].title), "stringByReplacingOccurrencesOfString:withString:", id, text("%@"), id, appName());
  id alert = ((id(*)(id, SEL, id, id, long))msgSend)(
      getClass("UIAlertController"), selector("alertControllerWithTitle:message:preferredStyle:"), title,
      text(kWords[w].message), 1 /*an alert*/);
  id (*action)(id, SEL, id, long, id) = (id (*)(id, SEL, id, long, id))msgSend;
  SEL make = selector("actionWithTitle:style:handler:");
  M1(void, alert, "addAction:", id,
     action(getClass("UIAlertAction"), make, text(kWords[w].no), 1 /*cancel*/, (id)^(id a) { (void)a, answered(0); }));
  M1(void, alert, "addAction:", id,
     action(getClass("UIAlertAction"), make, text(kWords[w].yes), 0 /*default*/, (id)^(id a) { (void)a, answered(1); }));

  g_lastWindow = keyWindow(app);
  if (g_lastWindow) M0(id, g_lastWindow, "retain");
  g_askWindow = M1(id, M0(id, getClass("UIWindow"), "alloc"), "initWithWindowScene:", id, scene);
  id root = M0(id, getClass("UIViewController"), "new");
  M1(void, g_askWindow, "setRootViewController:", id, root);
  M1(void, g_askWindow, "setWindowLevel:", double, 2001);  // over the app's own alerts
  M0(void, g_askWindow, "makeKeyAndVisible");
  ((void (*)(id, SEL, id, BOOL, id))msgSend)(root, selector("presentViewController:animated:completion:"), alert, 1, 0);
  M0(void, root, "release");
}

// On the main queue. block: a completion block, retained.
static void ask(void *block) {
  long status = notificationStatus();
  if (status == kDenied || status == kAuthorized) {
    later(block, status == kDenied ? tellNo : tellYes);
    return;
  }
  if (!g_askers) g_askers = M0(id, getClass("NSMutableArray"), "new");
  M1(void, g_askers, "addObject:", id, block);
  M0(void, block, "release");
  if (g_asking) return;
  g_asking = 1;
  showQuestion(0);
}

// Provisional: the app wants no question, and iOS asks none.
static void askQuietly(void *block) {
  long status = notificationStatus();
  if (status == kUnasked) M2(void, defaults(), "setInteger:forKey:", long, kProvisional, id, text(kAllowed));
  later(block, status == kDenied ? tellNo : tellYes);
}

// -[UNUserNotificationCenter requestAuthorizationWithOptions:completionHandler:]
static void requestNotifications(id self, SEL cmd, unsigned long options, id completion) {
  (void)self, (void)cmd;
  id block = completion ? completion : (id)^(BOOL granted, id error) { (void)granted, (void)error; };
  dispatch_after_f(dispatch_time(0, 0), _dispatch_main_q, M0(id, block, "copy"),
                   options & kProvisionalOption ? askQuietly : ask);
}

// -[UNUserNotificationCenter getNotificationSettingsWithCompletionHandler:]
static void giveSettings(id self, SEL cmd, id completion) {
  (void)self, (void)cmd;
  if (completion) later(M0(id, completion, "copy"), tellSettings);
}

static void answerNotifications(void) {
  if (g_settings[0]) return;
  allocateClassPair = (Class (*)(Class, const char *, unsigned long))dlsym(RTLD_DEFAULT, "objc_allocateClassPair");
  registerClassPair = (void (*)(Class))dlsym(RTLD_DEFAULT, "objc_registerClassPair");
  addMethod = (BOOL (*)(Class, SEL, void *, const char *))dlsym(RTLD_DEFAULT, "class_addMethod");
  id center = getClass("UNUserNotificationCenter");
  if (!center || !allocateClassPair || !registerClassPair || !addMethod) return;
  id request = instanceMethod(center, selector("requestAuthorizationWithOptions:completionHandler:"));
  id settings = instanceMethod(center, selector("getNotificationSettingsWithCompletionHandler:"));
  if (!request || !settings || !makeSettings()) return;
  setImplementation(request, requestNotifications);
  setImplementation(settings, giveSettings);
}

// The clipboard, plain text. AppClipboard.java writes Android's into kClipIn; it goes on iOS's when the
// app is in front, and at once at kClip, which ipa-board posts. What the app copies goes into kClipOut,
// or no text for anything else. Both start with a line with the app's bundle ID.
static const char kClip[] = "ma7moud3ly.ipaengine.clip";
static const char kClipIn[] = PICK_DIR "clip-in", kClipOut[] = PICK_DIR "clip-out";
enum { kClipMost = 100000 };  // characters; AppClipboard.java's MOST
static id g_clip;  // the text Android's clipboard still has, retained, or 0

// The files' first line for this app.
static id clipLine(void) {
  id name = M0(id, M0(id, getClass("NSBundle"), "mainBundle"), "bundleIdentifier");
  return name ? M1(id, name, "stringByAppendingString:", id, string("\n")) : string("\n");
}

static id clipboard(void) { return M0(id, getClass("UIPasteboard"), "generalPasteboard"); }

static void takeClip(void *arg) {
  (void)arg;
  id app = M0(id, getClass("UIApplication"), "sharedApplication"), path = string(kClipIn);
  if (!app || M0(long, app, "applicationState") != 0 /*active*/) return;
  id text = ((id(*)(id, SEL, id, unsigned long, id *))msgSend)(
      getClass("NSString"), selector("stringWithContentsOfFile:encoding:error:"), path, 4 /*UTF-8*/, 0);
  id line = clipLine();
  if (!text || !M1(BOOL, text, "hasPrefix:", id, line)) return;  // or for the next app, while this one ends
  text = M1(id, text, "substringFromIndex:", unsigned long, M0(unsigned long, line, "length"));
  removeFile(path);
  if (!M0(long, text, "length")) return;
  if (g_clip) M0(void, g_clip, "release");
  g_clip = M0(id, text, "retain");
  M1(void, clipboard(), "setString:", id, text);
}

// arg: what the app copied, retained, empty if it is not text; or 0.
static void giveClip(void *arg) {
  id text = arg;
  if (!text) return;
  long length = M0(long, text, "length");
  if (length <= kClipMost && !(g_clip && M1(BOOL, text, "isEqualToString:", id, g_clip))) {
    ((BOOL(*)(id, SEL, id, BOOL, unsigned long, id))msgSend)(
        M1(id, clipLine(), "stringByAppendingString:", id, text), selector("writeToFile:atomically:encoding:error:"), string(kClipOut), 1, 4 /*UTF-8*/, 0);
    if (g_clip) M0(void, g_clip, "release");
    g_clip = 0;  // Android has the app's now
  }
  M0(void, text, "release");
}

// Off the main queue: the first text read in a start of iOS can take seconds.
static void readClip(void *arg) {
  (void)arg;
  id board = clipboard(), text = M0(id, board, "string");
  if (!text && !M0(BOOL, board, "hasStrings")) text = string("");
  dispatch_after_f(dispatch_time(0, 0), _dispatch_main_q, text ? M0(id, text, "retain") : 0, giveClip);
}

static void copied(void) {
  id app = M0(id, getClass("UIApplication"), "sharedApplication");
  if (app && M0(long, app, "applicationState") == 0 /*active*/)
    dispatch_after_f(dispatch_time(0, 0), dispatch_get_global_queue(0, 0), 0, readClip);
}

static void onNotification(const char *name, id block) {
  ((id(*)(id, SEL, id, id, id, id))msgSend)(M0(id, getClass("NSNotificationCenter"), "defaultCenter"),
                                            selector("addObserverForName:object:queue:usingBlock:"), string(name), 0, 0, block);
}

static void shareClipboard(void) {
  if (!getClass("UIPasteboard")) return;
  onNotification("UIPasteboardChangedNotification", (id)^(id note) { (void)note, copied(); });
  onNotification("UIApplicationDidBecomeActiveNotification", (id)^(id note) { (void)note, takeClip(0); });
  int token;
  notify_register_dispatch(kClip, &token, dispatch_get_global_queue(0, 0), ^(int t) {
    (void)t, dispatch_after_f(dispatch_time(0, 0), _dispatch_main_q, 0, takeClip);
  });
  takeClip(0);  // the app can be active already
}

__attribute__((constructor)) static void load(void) {
  getClass = (id (*)(const char *))dlsym(RTLD_DEFAULT, "objc_getClass");
  selector = (SEL (*)(const char *))dlsym(RTLD_DEFAULT, "sel_registerName");
  msgSend = dlsym(RTLD_DEFAULT, "objc_msgSend");
  instanceMethod = (id (*)(Class, SEL))dlsym(RTLD_DEFAULT, "class_getInstanceMethod");
  setImplementation = (void *(*)(id, void *))dlsym(RTLD_DEFAULT, "method_setImplementation");
  implementation = (void *(*)(id))dlsym(RTLD_DEFAULT, "method_getImplementation");
  if (!getClass || !selector || !msgSend || !instanceMethod || !setImplementation || !implementation) return;
  takeLinks();
  // Before the app's own code: Flutter reads the key as it starts.
  id bundle = getClass("NSBundle");
  id method = bundle ? instanceMethod(bundle, selector("objectForInfoDictionaryKey:")) : 0;
  if (method) {
    g_infoValue = (id (*)(id, SEL, id))implementation(method);
    setImplementation(method, infoValue);
  }
  answerNotifications();  // before the app's own code too: some ask as they start
  dispatch_after_f(dispatch_time(0, 0), _dispatch_main_q, 0, start);
}
