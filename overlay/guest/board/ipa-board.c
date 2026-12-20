// SPDX-License-Identifier: GPL-3.0-or-later
// ipa-board: app mode's system app in place of SpringBoard (docs/ipa-board.md in IPA Runtime).
// It starts FrontBoard's system shell, creates a scene for the app /private/var/idroid/app-mode
// names, shows it full screen and brings it to the foreground: FrontBoard launches the app.
// No Home Screen, Lock Screen, wallpaper or widgets. It logs to /private/var/tmp/ipa-board.log.
//
// Built as ipa-launch is (scripts/build-board.sh): no iOS SDK, libSystem alone; UIKit,
// FrontBoard and the Objective-C runtime through dlopen and dlsym; blocks with -fblocks.
// The calls: FBSystemShellInitialize, UIApplicationMain with a UISystemShellApplication
// subclass, FBSceneWorkspace createScene:, UIRootWindowScenePresentationBinder addScene:,
// FBScene performUpdate:.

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

#define RTLD_NOW 0x2
#define RTLD_DEFAULT ((void *)-2)
#define O_RDONLY 0
#define O_WRONLY 1
#define O_APPEND 0x8
#define O_CREAT 0x200

static const char kConfig[] = "/private/var/idroid/app-mode";
static const char kLog[] = "/private/var/tmp/ipa-board.log";

static id (*getClass)(const char *);
static SEL (*selector)(const char *);
static void *msgSend;
static Class (*allocateClassPair)(Class, const char *, size_t);
static void (*registerClassPair)(Class);
static BOOL (*addMethod)(Class, SEL, void *, const char *);
static Class (*classOf)(id);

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
    return;
  }

  g_workspace = M1(id, M0(id, getClass("FBSceneWorkspace"), "alloc"), "initWithIdentifier:", id, str("dev.ipa.board"));
  g_scene = M1(id, g_workspace, "createScene:", id, (id)^(id b) {
    M1(void, b, "setIdentifier:", id, str("dev.ipa.board.app"));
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
    return;
  }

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
  // What SpringBoard posts once its Home Screen is up: the Android app takes it as the end of
  // the boot (guest/installer writes home-ready).
  notify_post("com.apple.springboard.finishedstartup");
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
