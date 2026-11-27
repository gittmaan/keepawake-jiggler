#ifndef KEEPAWAKE_MENUBAR_DARWIN_H
#define KEEPAWAKE_MENUBAR_DARWIN_H

// Builds the status item and menu. Must be called on the main thread.
void mb_init(const char *tooltip, int visible);
// Runs the Cocoa event loop until mb_stop. Must be called on the main thread.
void mb_loop(void);
// Ends mb_loop. Safe to call from any thread.
void mb_stop(void);

// The setters below are safe to call from any thread; they take effect on the
// main thread. ident is a menu item identifier such as "pause" or "key:ctrl".
void mb_set_title(const char *ident, const char *title);
void mb_set_checked(const char *ident, int on);
void mb_set_visible(int visible);
void mb_set_dimmed(int dimmed);

// Accessibility: whether the process is trusted, and the same check with the
// system "grant access" prompt when it is not.
int mb_is_trusted(void);
int mb_request_accessibility(void);

#endif
