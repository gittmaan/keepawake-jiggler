//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation

#include <CoreGraphics/CoreGraphics.h>
#include <CoreFoundation/CoreFoundation.h>
#include <string.h>
#include <unistd.h>

struct app_window {
	int pid;
	double x, y, w, h;
	char owner[256];
	char title[256];
};

// list_app_windows lists the normal (layer 0) windows of other applications.
// Unlike the on-screen-only list it also returns windows on other Spaces, in
// full screen on another Space, and hidden apps, which is where a Citrix
// session usually is.
static int list_app_windows(struct app_window *out, int max) {
	CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (list == NULL) {
		return 0;
	}
	pid_t self = getpid();
	CFIndex count = CFArrayGetCount(list);
	int n = 0;
	for (CFIndex i = 0; i < count && n < max; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(list, i);
		if (info == NULL) {
			continue;
		}
		int layer = -1;
		CFNumberRef layerRef = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowLayer);
		if (layerRef != NULL) {
			CFNumberGetValue(layerRef, kCFNumberIntType, &layer);
		}
		if (layer != 0) {
			continue;
		}
		int pid = 0;
		CFNumberRef pidRef = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (pidRef != NULL) {
			CFNumberGetValue(pidRef, kCFNumberIntType, &pid);
		}
		if (pid <= 0 || pid == self) {
			continue;
		}
		CFDictionaryRef b = (CFDictionaryRef)CFDictionaryGetValue(info, kCGWindowBounds);
		CGRect r;
		if (b == NULL || !CGRectMakeWithDictionaryRepresentation(b, &r)) {
			continue;
		}
		// Skip slivers: helper and backing windows that are not real windows.
		if (r.size.width < 80 || r.size.height < 80) {
			continue;
		}
		struct app_window *w = &out[n];
		memset(w, 0, sizeof(*w));
		CFStringRef owner = (CFStringRef)CFDictionaryGetValue(info, kCGWindowOwnerName);
		if (owner != NULL) {
			CFStringGetCString(owner, w->owner, sizeof(w->owner), kCFStringEncodingUTF8);
		}
		if (w->owner[0] == '\0') {
			continue;
		}
		CFStringRef title = (CFStringRef)CFDictionaryGetValue(info, kCGWindowName);
		if (title != NULL) {
			CFStringGetCString(title, w->title, sizeof(w->title), kCFStringEncodingUTF8);
		}
		w->pid = pid;
		w->x = r.origin.x;
		w->y = r.origin.y;
		w->w = r.size.width;
		w->h = r.size.height;
		n++;
	}
	CFRelease(list);
	return n;
}
*/
import "C"

import (
	"errors"

	"keepawake-jiggler/internal/core"
)

func appWindows() []core.Target {
	const max = 2048
	buf := make([]C.struct_app_window, max)
	n := int(C.list_app_windows(&buf[0], C.int(max)))
	out := make([]core.Target, 0, n)
	for i := 0; i < n; i++ {
		w := buf[i]
		out = append(out, core.Target{
			PID:   int32(w.pid),
			App:   C.GoString(&w.owner[0]),
			Title: C.GoString(&w.title[0]),
			Bounds: core.Rect{
				MinX: float64(w.x), MinY: float64(w.y),
				MaxX: float64(w.x + w.w), MaxY: float64(w.y + w.h),
			},
			Known: true,
		})
	}
	return out
}

// RunningApps lists the applications that have a normal window, on this
// Space or another.
func RunningApps() ([]string, error) {
	targets := appWindows()
	if len(targets) == 0 {
		return nil, errors.New("no application windows found")
	}
	return appNames(targets), nil
}

// nativeWindowLister is implemented by real platform backends that enumerate
// windows across all Spaces via the CGI API. Backends that do not implement
// it (e.g. test fakes) fall back to ListTargets instead.
type nativeWindowLister interface {
	nativeWindows() []core.Target
}

// AllTargets lists the windows a nudge can be aimed at, including those on
// other Spaces. It falls back to the on-screen list if that finds nothing.
func AllTargets(b core.Backend) ([]core.Target, error) {
	if nl, ok := b.(nativeWindowLister); ok {
		if t := nl.nativeWindows(); len(t) > 0 {
			return t, nil
		}
	}
	return b.ListTargets()
}
