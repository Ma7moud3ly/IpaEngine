// SPDX-License-Identifier: GPL-3.0-or-later
// ipa-board: app mode's system app in place of SpringBoard (docs/ipa-board.md in IpaEngine).
// It starts FrontBoard's system shell, creates a scene for the app /private/var/idroid/app-mode
// names, shows it full screen and brings it to the foreground: FrontBoard launches the app.
// When the app ends it is launched again, up to kMaxFails short runs in a row.
// No Home Screen, Lock Screen, wallpaper or widgets. It logs to /private/var/tmp/ipa-board.log.
// After an uninstall (the Android app writes /private/var/idroid/ls-rebuild) it rebuilds
// Launch Services' database, which then drops the deleted app.
//
// Built as ipa-launch is (scripts/build-board.sh): no iOS SDK, libSystem alone; UIKit,
// FrontBoard and the Objective-C runtime through dlopen and dlsym; blocks with -fblocks.
// The calls: FBSystemShellInitialize, UIApplicationMain with a UISystemShellApplication
// subclass, FBSceneWorkspace createScene:, UIRootWindowScenePresentationBinder addScene:,
// FBScene performUpdate:, FBProcessManager addObserver:.

typedef unsigned long size_t;
typedef long ssize_t;
typedef void *id;
typedef void *SEL;
typedef void *Class;
typedef signed char BOOL;
typedef struct { double x, y, w, h; } CGRect;

extern void *dlopen(const char *path, int mode);
extern void *dlsym(void *handle, const char *symbol);
extern int open(const char *path, int flags, ...);
extern ssize_t read(int fd, void *buf, size_t n);
extern ssize_t write(int fd, const void *buf, size_t n);
extern int close(int fd);
extern int vsnprintf(char *buf, size_t n, const char *fmt, __builtin_va_list ap);
extern int gettimeofday(void *tv, void *tz);
extern unsigned notify_post(const char *name);
extern int unlink(const char *path);
extern int pthread_create(void **thread, const void *attr, void *(*start)(void *), void *arg);

#define RTLD_NOW 0x2
#define RTLD_DEFAULT ((void *)-2)
#define O_RDONLY 0
#define O_WRONLY 1
#define O_APPEND 0x8
#define O_CREAT 0x200

static const char kConfig[] = "/private/var/idroid/app-mode";
static const char kLog[] = "/private/var/tmp/ipa-board.log";
static const char kRebuild[] = "/private/var/idroid/ls-rebuild";

static id (*getClass)(const char *);
static SEL (*selector)(const char *);
static void *msgSend;
static Class (*allocateClassPair)(Class, const char *, size_t);
static void (*registerClassPair)(Class);
static BOOL (*addMethod)(Class, SEL, void *, const char *);
static Class (*classOf)(id);
static void *(*poolPush)(void);
static void (*poolPop)(void *);

// objc_msgSend with 0, 1 or 2 arguments of the given types.
#define M0(R, o, s) ((R(*)(id, SEL))msgSend)((id)(o), selector(s))
#define M1(R, o, s, T1, a) ((R(*)(id, SEL, T1))msgSend)((id)(o), selector(s), a)
#define M2(R, o, s, T1, a, T2, b) ((R(*)(id, SEL, T1, T2))msgSend)((id)(o), selector(s), a, b)

static void blog(const char *fmt, ...) {
  struct { long sec; int usec; } tv;
  gettimeofday(&tv, 0);
  char buf[512];
  int n = 0;
  long ms = tv.sec % 100000 * 1000 + tv.usec / 1000;
  // "SSSSS.mmm " then the message.
  for (long d = 10000000; d; d /= 10) {
    buf[n++] = (char)('0' + ms / d % 10);
    if (d == 1000) buf[n++] = '.';
  }
  buf[n++] = ' ';
  __builtin_va_list ap;
  __builtin_va_start(ap, fmt);
  int m = vsnprintf(buf + n, sizeof buf - n - 1, fmt, ap);
  __builtin_va_end(ap);
  if (m < 0) return;
  n += m < (int)(sizeof buf) - n - 1 ? m : (int)(sizeof buf) - n - 2;
  buf[n++] = '\n';
  int fd = open(kLog, O_WRONLY | O_APPEND | O_CREAT, 0644);
  if (fd < 0) return;
  write(fd, buf, n);
  close(fd);
}

static id str(const char *s) { return M1(id, getClass("NSString"), "stringWithUTF8String:", const char *, s); }

static int can(id o, const char *s) {
  if (o && M1(BOOL, o, "respondsToSelector:", SEL, selector(s))) return 1;
  blog("missing: %s on %p", s, o);
  return 0;
}

static id make(const char *cls) { return M0(id, M0(id, getClass(cls), "alloc"), "init"); }

// The bundle ID in kConfig, up to its first space or newline; 0 when there is none.
static int bundleID(char *out, size_t cap) {
  int fd = open(kConfig, O_RDONLY);
  if (fd < 0) return 0;
  ssize_t n = read(fd, out, cap - 1);
  close(fd);
  if (n <= 0) return 0;
  ssize_t i = 0;
  while (i < n && out[i] > ' ') i++;
  out[i] = 0;
  return i > 0;
}

static char g_ident[256];
static id g_workspace, g_scene, g_binder;

// The app's runs. All on the main queue.
enum { kMaxFails = 5, kShortRunMs = 60000, kRelaunchMs = 1000 };
// The boot ends at the app's first content, or this long after its launch.
enum { kContentMs = 30000, kContentPollMs = 250, kContentReady = 2 };
static int g_launches, g_fails, g_relaunching, g_ready;
static long g_launchedAt, g_contentState;

static long nowMs(void) {
  struct { long sec; int usec; } tv;
  gettimeofday(&tv, 0);
  return tv.sec * 1000 + tv.usec / 1000;
}

static void format(char *out, size_t cap, const char *fmt, ...) {
  __builtin_va_list ap;
  __builtin_va_start(ap, fmt);
  vsnprintf(out, cap, fmt, ap);
  __builtin_va_end(ap);
}

// Runs fn on the main queue `ms` from now.
static int onMain(long ms, void (*fn)(void *)) {
  static void (*after)(unsigned long, void *, void *, void (*)(void *));
  static unsigned long (*at)(unsigned long, long);
  static void *mainQueue;
  if (!after) {
    at = (unsigned long (*)(unsigned long, long))dlsym(RTLD_DEFAULT, "dispatch_time");
    mainQueue = dlsym(RTLD_DEFAULT, "_dispatch_main_q");
    if (at && mainQueue)
      after = (void (*)(unsigned long, void *, void *, void (*)(void *)))dlsym(RTLD_DEFAULT, "dispatch_after_f");
  }
  if (!after) {
    blog("no main queue");
    return 0;
  }
  after(at(0, ms * 1000000), mainQueue, 0, fn);
  return 1;
}

// What SpringBoard posts once its Home Screen is up: the Android app takes it as the end of the
// boot and its start screen away (guest/installer writes home-ready). Once.
static void bootDone(void) {
  if (g_ready) return;
  g_ready = 1;
  notify_post("com.apple.springboard.finishedstartup");
}

// Ends the boot when the app's scene has content.
static void watchContent(void *arg) {
  (void)arg;
  if (g_ready) return;
  long state = g_scene ? M0(long, g_scene, "contentState") : 0;
  if (state != g_contentState) blog("app content state %ld", state);
  g_contentState = state;
  if (state == kContentReady || nowMs() - g_launchedAt >= kContentMs || !onMain(kContentPollMs, watchContent))
    bootDone();
}

static void showApp(void);

static void relaunch(void *arg) {
  (void)arg;
  g_relaunching = 0;
  showApp();
}

static void appEnded(void *arg) {
  (void)arg;
  if (g_relaunching) return;
  long ran = nowMs() - g_launchedAt;
  if (ran >= kShortRunMs) g_fails = 0;
  if (++g_fails > kMaxFails) {
    blog("app %s ended after %ld ms; not launched again", g_ident, ran);
    bootDone();
    return;
  }
  blog("app %s ended after %ld ms; launching it again (%d of %d)", g_ident, ran, g_fails, kMaxFails);
  g_relaunching = onMain(kRelaunchMs, relaunch);
}

// FBProcessManagerObserver. FrontBoard may call it on any queue.
static void didAddProcess(id self, SEL cmd, id manager, id process) {
  (void)self, (void)cmd, (void)manager, (void)process;
}

static void didRemoveProcess(id self, SEL cmd, id manager, id process) {
  (void)self, (void)cmd, (void)manager;
  id bundle = M0(id, process, "bundleIdentifier");
  if (!bundle || !M1(BOOL, bundle, "isEqualToString:", id, str(g_ident))) return;
  id why = M0(id, M0(id, process, "exitContext"), "description");
  blog("app process removed: %s", why ? M0(const char *, why, "UTF8String") : "?");
  onMain(0, appEnded);
}

static void watchProcesses(void) {
  Class cls = allocateClassPair(getClass("NSObject"), "IPABoardProcessObserver", 0);
  if (!cls) return;
  addMethod(cls, selector("processManager:didAddProcess:"), (void *)didAddProcess, "v@:@@");
  addMethod(cls, selector("processManager:didRemoveProcess:"), (void *)didRemoveProcess, "v@:@@");
  registerClassPair(cls);
  static id observer;  // kept: the manager need not retain it
  observer = make("IPABoardProcessObserver");
  id manager = M0(id, getClass("FBProcessManager"), "sharedInstance");
  if (can(manager, "addObserver:")) M1(void, manager, "addObserver:", id, observer);
}

// Takes the ended app's scene off the display. Its next run gets a new one.
static void dropScene(void) {
  if (!g_scene) return;
  M1(void, g_binder, "removeScene:", id, g_scene);
  if (M0(BOOL, g_scene, "isValid")) M0(void, g_scene, "invalidate");
  M0(void, g_scene, "release");
  g_scene = 0;
}

// Creates the app's scene in workspace dev.ipa.board, adds it to a root binder (a root window
// of the display's that shows the scenes added to it, as SpringBoard shows apps) and brings it
// to the foreground with an execution context: FrontBoard launches the app.
static void showApp(void) {
  id process = M1(id, getClass("RBSProcessIdentity"), "identityForEmbeddedApplicationIdentifier:", id, str(g_ident));
  id client = M1(id, getClass("FBSSceneClientIdentity"), "identityForProcessIdentity:", id, process);
  id display = M0(id, getClass("FBDisplayManager"), "mainConfiguration");
  id spec = M0(id, getClass("UIApplicationSceneSpecification"), "specification");
  CGRect frame = M0(CGRect, M0(id, getClass("UIScreen"), "mainScreen"), "bounds");
  if (!process || !client || !display || !spec) {
    blog("app %s: process %p client %p display %p spec %p", g_ident, process, client, display, spec);
    bootDone();
    return;
  }

  dropScene();
  if (!g_workspace) {
    g_workspace = M1(id, M0(id, getClass("FBSceneWorkspace"), "alloc"), "initWithIdentifier:", id, str("dev.ipa.board"));
    watchProcesses();
  }
  char name[64];
  format(name, sizeof name, "dev.ipa.board.app.%d", ++g_launches);
  id sceneName = str(name);
  g_scene = M1(id, g_workspace, "createScene:", id, (id)^(id b) {
    M1(void, b, "setIdentifier:", id, sceneName);
    M1(void, b, "setClientIdentity:", id, client);
    M1(void, b, "setSpecification:", id, spec);
    M1(void, b, "configureParameters:", id, (id)^(id p) {
      M1(void, p, "updateSettingsWithBlock:", id, (id)^(id s) {
        if (can(s, "setDisplayConfiguration:")) M1(void, s, "setDisplayConfiguration:", id, display);
        M1(void, s, "setFrame:", CGRect, frame);
        M1(void, s, "setLevel:", double, 1.0);
        M1(void, s, "setInterfaceOrientation:", long, 1);  // portrait
        M1(void, s, "setForeground:", BOOL, 0);
        if (M1(BOOL, s, "respondsToSelector:", SEL, selector("setStatusBarDisabled:")))
          M1(void, s, "setStatusBarDisabled:", BOOL, 1);
      });
    });
  });
  if (!g_scene) {
    blog("no scene for %s", g_ident);
    bootDone();
    return;
  }
  M0(id, g_scene, "retain");

  if (!g_binder)
    g_binder = M2(id, M0(id, getClass("UIRootWindowScenePresentationBinder"), "alloc"),
                  "initWithPriority:displayConfiguration:", long, 0, id, display);
  M1(void, g_binder, "addScene:", id, g_scene);

  M1(void, g_scene, "performUpdate:", id, (id)^(id s, id transition) {
    M1(void, s, "setForeground:", BOOL, 1);
    id context = make("FBMutableProcessExecutionContext");
    M1(void, context, "setIdentity:", id, process);
    if (can(transition, "setExecutionContext:")) M1(void, transition, "setExecutionContext:", id, context);
  });
  blog("app %s asked to the foreground", g_ident);
  g_launchedAt = nowMs();
  if (g_launches == 1) watchContent(0);
}

// Rebuilds Launch Services' database from the bundles on disk, as the installer does after it
// removes an app (guest/installer), then deletes kRebuild. On its own thread.
static void *rebuildApps(void *arg) {
  (void)arg;
  void *pool = poolPush ? poolPush() : 0;
  static const char kSel[] = "_LSPrivateRebuildApplicationDatabasesForSystemApps:internal:user:";
  id ws = M0(id, getClass("LSApplicationWorkspace"), "defaultWorkspace");
  if (can(ws, kSel)) {
    BOOL ok = ((BOOL(*)(id, SEL, BOOL, BOOL, BOOL))msgSend)(ws, selector(kSel), 1, 0, 0);
    blog("Launch Services rebuilt after an uninstall: %d", ok);
    if (ok) unlink(kRebuild);
  }
  if (pool) poolPop(pool);
  return 0;
}

// +[IPABoard _newApplicationInitializationContext]: UIKit asks the factory class (Info.plist's
// UIApplicationInitializationContextFactoryClass) for the system app's own context.
static id newInitializationContext(id self, SEL cmd) {
  (void)self, (void)cmd;
  return M0(id, M0(id, getClass("UISApplicationInitializationContext"), "defaultContext"), "mutableCopy");
}

static void uncaught(id exception) {
  id name = M0(id, exception, "name"), reason = M0(id, exception, "reason");
  blog("uncaught exception %s: %s", name ? M0(const char *, name, "UTF8String") : "?",
       reason ? M0(const char *, reason, "UTF8String") : "?");
}

static BOOL didFinishLaunching(id self, SEL cmd, id app, id options) {
  (void)self, (void)cmd, (void)app, (void)options;
  // The display starts in secure mode (the device locked), showing secure windows only.
  void (*setSecureMode)(BOOL) = (void (*)(BOOL))dlsym(RTLD_DEFAULT, "BKSDisplaySetSecureMode");
  if (setSecureMode) setSecureMode(0);
  // The system shell has finished launching: backboardd takes its boot screen away.
  id shell = M0(id, getClass("FBSystemShell"), "sharedInstance");
  if (can(shell, "readyForInteraction")) M0(void, shell, "readyForInteraction");
  blog("ready");
  int marker = open(kRebuild, O_RDONLY);
  if (marker >= 0) {
    close(marker);
    void *thread;
    if (pthread_create(&thread, 0, rebuildApps, 0) != 0) blog("no thread for the rebuild");
  }
  // "-": no app chosen yet (IpaApps.NONE); iOS runs to install one.
  if (g_ident[0] == '-' && !g_ident[1]) {
    bootDone();
    return 1;
  }
  showApp();
  return 1;
}

int main(int argc, char **argv) {
  blog("start");
  if (!bundleID(g_ident, sizeof g_ident)) {
    blog("no app in %s", kConfig);
    return 1;
  }
  dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", RTLD_NOW);
  void *uikit = dlopen("/System/Library/Frameworks/UIKit.framework/UIKit", RTLD_NOW);
  void *fb = dlopen("/System/Library/PrivateFrameworks/FrontBoard.framework/FrontBoard", RTLD_NOW);
  dlopen("/System/Library/PrivateFrameworks/FrontBoardServices.framework/FrontBoardServices", RTLD_NOW);
  dlopen("/System/Library/PrivateFrameworks/RunningBoardServices.framework/RunningBoardServices", RTLD_NOW);
  dlopen("/System/Library/PrivateFrameworks/UIKitServices.framework/UIKitServices", RTLD_NOW);
  dlopen("/System/Library/PrivateFrameworks/BackBoardServices.framework/BackBoardServices", RTLD_NOW);
  void *objc = dlopen("/usr/lib/libobjc.A.dylib", RTLD_NOW);
  if (!objc || !uikit || !fb) {
    blog("dlopen failed: objc %p uikit %p frontboard %p", objc, uikit, fb);
    return 1;
  }
  getClass = (id (*)(const char *))dlsym(objc, "objc_getClass");
  selector = (SEL (*)(const char *))dlsym(objc, "sel_registerName");
  msgSend = dlsym(objc, "objc_msgSend");
  allocateClassPair = (Class (*)(Class, const char *, size_t))dlsym(objc, "objc_allocateClassPair");
  registerClassPair = (void (*)(Class))dlsym(objc, "objc_registerClassPair");
  addMethod = (BOOL (*)(Class, SEL, void *, const char *))dlsym(objc, "class_addMethod");
  classOf = (Class (*)(id))dlsym(objc, "object_getClass");
  poolPush = (void *(*)(void))dlsym(objc, "objc_autoreleasePoolPush");
  poolPop = (void (*)(void *))dlsym(objc, "objc_autoreleasePoolPop");
  void (*setUncaught)(void (*)(id)) = (void (*)(void (*)(id)))dlsym(RTLD_DEFAULT, "NSSetUncaughtExceptionHandler");
  if (setUncaught) setUncaught(uncaught);
  id (*shellInitialize)(id) = (id (*)(id))dlsym(fb, "FBSystemShellInitialize");
  int (*appMain)(int, char **, id, id) = (int (*)(int, char **, id, id))dlsym(uikit, "UIApplicationMain");
  if (!getClass || !selector || !msgSend || !allocateClassPair || !registerClassPair || !addMethod ||
      !classOf || !shellInitialize || !appMain) {
    blog("dlsym failed");
    return 1;
  }

  Class base = getClass("UISystemShellApplication");
  Class board = allocateClassPair(base, "IPABoard", 0);
  if (!board) {
    blog("no UISystemShellApplication");
    return 1;
  }
  addMethod(board, selector("application:didFinishLaunchingWithOptions:"), (void *)didFinishLaunching, "B@:@@");
  addMethod(classOf(board), selector("_newApplicationInitializationContext"), (void *)newInitializationContext, "@@:");
  registerClassPair(board);

  // As ClarityBoard: the system shell, and the service apps ask for their initialization
  // context, which may request scenes.
  shellInitialize((id)^(id options) {
    M1(void, options, "setRegisterAdditionalServicesBlock:", id, (id)^{
      id context = M0(id, M0(id, getClass("UISApplicationInitializationContext"), "defaultContext"), "mutableCopy");
      M1(void, context, "setSupportAppSceneRequests:", BOOL, 1);
      id service = M0(id, getClass("UISApplicationSupportService"), "sharedInstance");
      M1(void, service, "setDefaultContext:", id, context);
      M0(void, service, "start");
    });
  });
  blog("shell initialized; app %s", g_ident);
  return appMain(argc, argv, str("IPABoard"), str("IPABoard"));
}
