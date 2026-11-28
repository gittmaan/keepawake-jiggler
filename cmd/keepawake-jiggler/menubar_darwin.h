#ifndef KEEPAWAKE_MENUBAR_DARWIN_H
#define KEEPAWAKE_MENUBAR_DARWIN_H

// Builds the status item and menu. Must be called on the main thread.
void mb_init(const char *tooltip, int visible);
// Runs the Cocoa event loop until mb_stop. Must be called on the main thread.
void mb_loop(void);
// Ends mb_loop. Safe to call from any thread.
void mb_stop(void);

// The setters below are safe to call from any thread. On the main thread they
// act at once (so a menu can be updated just before it opens); from another
// thread they are queued to it. ident is a menu item identifier such as
// "pause" or "key:ctrl".
void mb_set_title(const char *ident, const char *title);
void mb_set_checked(const char *ident, int on);
void mb_set_visible(int visible);
void mb_set_dimmed(int dimmed);

// Replaces the Apps submenu. Both arguments are newline-separated lists of
// application names; selected is the subset that is ticked.
void mb_set_apps(const char *names, const char *selected);

// Asks for a custom interval in a small window. Returns the text typed
// (free it with free()), or NULL if the person cancelled.
char *mb_prompt_interval(const char *current);
// Shows a message window.
void mb_alert(const char *title, const char *message);

// Accessibility: whether the process is trusted, and the same check with the
// system "grant access" prompt when it is not.
int mb_is_trusted(void);
int mb_request_accessibility(void);

#endif
