// SPDX-License-Identifier: GPL-3.0-or-later
// ipa-launch: app mode. Opens the app whose bundle ID /private/var/idroid/app-mode holds once
// SpringBoard takes it, then looks every second and opens it again when another app or the
// Home Screen is in front, so leaving it brings it back. Without the file it ends at once.
//
// Built without the iOS SDK (scripts/build-applaunch.sh): it links libSystem alone and reaches
// Foundation, CoreServices, SpringBoardServices and the Objective-C runtime through dlopen and
// dlsym.

typedef unsigned long size_t;
typedef long ssize_t;
typedef void *id;
typedef void *SEL;

extern void *dlopen(const char *path, int mode);
extern void *dlsym(void *handle, const char *symbol);
extern int open(const char *path, int flags, ...);
extern ssize_t read(int fd, void *buf, size_t n);
extern int close(int fd);
extern int usleep(unsigned int usec);

#define RTLD_NOW 0x2
#define RTLD_DEFAULT ((void *)-2)
#define O_RDONLY 0

static const char kConfig[] = "/private/var/idroid/app-mode";

static id (*getClass)(const char *);
static SEL (*selector)(const char *);
static void *(*poolPush)(void);
static void (*poolPop)(void *);
static void *msgSend;
static void *(*frontmost)(void);  // SBSCopyFrontmostApplicationDisplayIdentifier: a CFString
static int (*cfString)(void *, char *, long, unsigned int);  // CFStringGetCString
static void (*cfRelease)(void *);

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

// [[LSApplicationWorkspace defaultWorkspace] openApplicationWithBundleID:ident]
static int openApp(const char *ident) {
  void *pool = poolPush();
  id (*send0)(id, SEL) = (id (*)(id, SEL))msgSend;
  id (*sendStr)(id, SEL, const char *) = (id (*)(id, SEL, const char *))msgSend;
  signed char (*sendId)(id, SEL, id) = (signed char (*)(id, SEL, id))msgSend;
  int ok = 0;
  id workspaceClass = getClass("LSApplicationWorkspace");
  id stringClass = getClass("NSString");
  if (workspaceClass && stringClass) {
    id ws = send0(workspaceClass, selector("defaultWorkspace"));
    id name = sendStr(stringClass, selector("stringWithUTF8String:"), ident);
    if (ws && name) ok = sendId(ws, selector("openApplicationWithBundleID:"), name);
  }
  poolPop(pool);
  return ok;
}

// Whether ident is the app in front; with no way to tell, never.
static int inFront(const char *ident) {
  if (!frontmost || !cfString || !cfRelease) return 0;
  void *front = frontmost();
  if (!front) return 0;
  char name[256];
  int same = cfString(front, name, sizeof name, 0x08000100 /* UTF-8 */);
  cfRelease(front);
  if (!same) return 0;
  for (int i = 0;; i++) {
    if (name[i] != ident[i]) return 0;
    if (!name[i]) return 1;
  }
}

int main(void) {
  char ident[256];
  if (!bundleID(ident, sizeof ident)) return 0;
  dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", RTLD_NOW);
  dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", RTLD_NOW);
  void *objc = dlopen("/usr/lib/libobjc.A.dylib", RTLD_NOW);
  if (!objc) return 1;
  getClass = (id (*)(const char *))dlsym(objc, "objc_getClass");
  selector = (SEL (*)(const char *))dlsym(objc, "sel_registerName");
  poolPush = (void *(*)(void))dlsym(objc, "objc_autoreleasePoolPush");
  poolPop = (void (*)(void *))dlsym(objc, "objc_autoreleasePoolPop");
  msgSend = dlsym(objc, "objc_msgSend");
  if (!getClass || !selector || !poolPush || !poolPop || !msgSend) return 1;
  void *sbs = dlopen("/System/Library/PrivateFrameworks/SpringBoardServices.framework/SpringBoardServices", RTLD_NOW);
  void *cf = dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", RTLD_NOW);
  if (sbs) frontmost = (void *(*)(void))dlsym(sbs, "SBSCopyFrontmostApplicationDisplayIdentifier");
  if (cf) {
    cfString = (int (*)(void *, char *, long, unsigned int))dlsym(cf, "CFStringGetCString");
    cfRelease = (void (*)(void *))dlsym(cf, "CFRelease");
  }
  for (;;) {
    // A new ID in the file takes effect at once; an emptied file ends app mode.
    if (!bundleID(ident, sizeof ident)) return 0;
    if (!inFront(ident)) openApp(ident);
    usleep(1000000);
  }
}
