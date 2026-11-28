// Native macOS menu bar item for keepawake-jiggler.
//
// The menu is fixed apart from the Apps submenu, which Go refills; Go decides
// what each item means. Items are identified by the strings in menubar.go
// (idPause, "interval:<seconds>", "key:<name>", "app:<name>", ...).

#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

#include <stdlib.h>
#include <string.h>

#include "menubar_darwin.h"
#include "_cgo_export.h"

static NSStatusItem *gItem;
static NSMenu *gMenu;
static id gTarget;

// Runs block on the main thread: at once if already there, queued otherwise.
static void onMain(void (^block)(void)) {
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_async(dispatch_get_main_queue(), block);
    }
}

static NSString *str(const char *s) {
    if (s == NULL) {
        return @"";
    }
    return [NSString stringWithUTF8String:s] ?: @"";
}

@interface MBTarget : NSObject <NSApplicationDelegate, NSMenuDelegate>
- (void)clicked:(NSMenuItem *)sender;
@end

@implementation MBTarget

- (void)clicked:(NSMenuItem *)sender {
    id ident = sender.representedObject;
    if ([ident isKindOfClass:[NSString class]]) {
        goMenuClicked((char *)[(NSString *)ident UTF8String]);
    }
}

// Refresh the list of running apps just before the menu is shown.
- (void)menuWillOpen:(NSMenu *)menu {
    if (menu == gMenu) {
        goMenuClicked((char *)"refresh");
    }
}

// Launching the app again (Finder, Spotlight, `open -a`) while it runs brings
// a hidden icon back.
- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)flag {
    goMenuClicked((char *)"show");
    return NO;
}

@end

static NSMenuItem *addItem(NSMenu *menu, NSString *title, NSString *ident, NSString *keyEquivalent) {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title
                                                  action:@selector(clicked:)
                                           keyEquivalent:keyEquivalent];
    item.target = gTarget;
    item.representedObject = ident;
    [menu addItem:item];
    return item;
}

// Adds a submenu. The parent item gets ident too, so Go can retitle it.
static NSMenuItem *addSubmenu(NSMenu *menu, NSString *title, NSString *ident,
                              NSArray<NSArray<NSString *> *> *rows) {
    NSMenuItem *parent = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
    parent.representedObject = ident;
    NSMenu *sub = [[NSMenu alloc] initWithTitle:title];
    sub.autoenablesItems = NO;
    for (NSArray<NSString *> *row in rows) {
        addItem(sub, row[0], row[1], @"");
    }
    parent.submenu = sub;
    [menu addItem:parent];
    return parent;
}

static NSMenuItem *findItem(NSMenu *menu, NSString *ident) {
    for (NSMenuItem *item in menu.itemArray) {
        id represented = item.representedObject;
        if ([represented isKindOfClass:[NSString class]] && [(NSString *)represented isEqualToString:ident]) {
            return item;
        }
        if (item.submenu) {
            NSMenuItem *found = findItem(item.submenu, ident);
            if (found) {
                return found;
            }
        }
    }
    return nil;
}

void mb_init(const char *tooltip, int visible) {
    @autoreleasepool {
        NSString *tip = str(tooltip);

        [NSApplication sharedApplication];
        // Accessory = no Dock icon and no app menu, only the status item.
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        gTarget = [[MBTarget alloc] init];
        [NSApp setDelegate:gTarget];

        gMenu = [[NSMenu alloc] initWithTitle:@"keepawake-jiggler"];
        gMenu.autoenablesItems = NO;
        gMenu.delegate = gTarget;

        NSMenuItem *status = [[NSMenuItem alloc] initWithTitle:@"Starting…" action:nil keyEquivalent:@""];
        status.representedObject = @"status";
        status.enabled = NO;
        [gMenu addItem:status];
        addItem(gMenu, @"Pause", @"pause", @"");
        addItem(gMenu, @"Nudge Now", @"nudge-now", @"");
        [gMenu addItem:[NSMenuItem separatorItem]];

        // Filled by mb_set_apps each time the menu opens.
        addSubmenu(gMenu, @"Apps", @"apps", @[]);

        NSMenuItem *interval = addSubmenu(gMenu, @"Interval", @"interval", @[
            @[@"30 seconds", @"interval:30"],
            @[@"1 minute",   @"interval:60"],
            @[@"2 minutes",  @"interval:120"],
            @[@"5 minutes",  @"interval:300"],
            @[@"10 minutes", @"interval:600"],
        ]);
        [interval.submenu addItem:[NSMenuItem separatorItem]];
        addItem(interval.submenu, @"Custom…", @"interval-custom", @"");

        addSubmenu(gMenu, @"Key", @"key", @[
            @[@"Control", @"key:ctrl"],
            @[@"Shift",   @"key:shift"],
            @[@"F16",     @"key:f16"],
            @[@"F17",     @"key:f17"],
            @[@"F18",     @"key:f18"],
            @[@"F19",     @"key:f19"],
        ]);
        [gMenu addItem:[NSMenuItem separatorItem]];
        addItem(gMenu, @"Accessibility Settings…", @"open-accessibility", @"");
        addItem(gMenu, @"Show Log", @"show-log", @"");
        addItem(gMenu, @"Hide Icon", @"hide", @"");
        addItem(gMenu, @"Quit keepawake-jiggler", @"quit", @"q");

        gItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
        gItem.menu = gMenu;

        NSStatusBarButton *button = gItem.button;
        button.toolTip = tip;
        NSImage *image = nil;
        if (@available(macOS 11.0, *)) {
            image = [NSImage imageWithSystemSymbolName:@"cup.and.saucer.fill"
                              accessibilityDescription:@"keepawake-jiggler"];
        }
        if (image) {
            image.template = YES;
            button.image = image;
        } else {
            button.title = @"KA";
        }

        // Set explicitly: macOS remembers a previous "hidden" state.
        gItem.visible = (visible != 0);
    }
}

void mb_loop(void) {
    [NSApp run];
}

void mb_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        // stop: only takes effect once another event is processed.
        NSEvent *wake = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                           location:NSMakePoint(0, 0)
                                      modifierFlags:0
                                          timestamp:0
                                       windowNumber:0
                                            context:nil
                                            subtype:0
                                              data1:0
                                              data2:0];
        [NSApp postEvent:wake atStart:YES];
    });
}

void mb_set_title(const char *ident, const char *title) {
    if (ident == NULL) {
        return;
    }
    NSString *i = str(ident);
    NSString *t = str(title);
    onMain(^{
        NSMenuItem *item = findItem(gMenu, i);
        if (item) {
            item.title = t;
        }
    });
}

void mb_set_checked(const char *ident, int on) {
    if (ident == NULL) {
        return;
    }
    NSString *i = str(ident);
    onMain(^{
        NSMenuItem *item = findItem(gMenu, i);
        if (item) {
            item.state = on ? NSControlStateValueOn : NSControlStateValueOff;
        }
    });
}

void mb_set_visible(int visible) {
    onMain(^{
        gItem.visible = (visible != 0);
    });
}

void mb_set_dimmed(int dimmed) {
    onMain(^{
        gItem.button.appearsDisabled = (dimmed != 0);
    });
}

void mb_set_apps(const char *names, const char *selected) {
    NSString *n = str(names);
    NSString *s = str(selected);
    onMain(^{
        NSMenuItem *parent = findItem(gMenu, @"apps");
        if (!parent || !parent.submenu) {
            return;
        }
        NSMenu *sub = parent.submenu;
        [sub removeAllItems];

        NSArray<NSString *> *all = n.length ? [n componentsSeparatedByString:@"\n"] : @[];
        NSSet<NSString *> *chosen = [NSSet setWithArray:(s.length ? [s componentsSeparatedByString:@"\n"] : @[])];

        for (NSString *name in all) {
            NSMenuItem *item = addItem(sub, name, [@"app:" stringByAppendingString:name], @"");
            item.state = [chosen containsObject:name] ? NSControlStateValueOn : NSControlStateValueOff;
        }
        if (all.count == 0) {
            NSMenuItem *none = [[NSMenuItem alloc] initWithTitle:@"No app windows found" action:nil keyEquivalent:@""];
            none.enabled = NO;
            [sub addItem:none];
        }
        [sub addItem:[NSMenuItem separatorItem]];
        NSMenuItem *clear = addItem(sub, @"Clear Selection", @"apps-clear", @"");
        clear.enabled = chosen.count > 0;
    });
}

char *mb_prompt_interval(const char *current) {
    __block char *result = NULL;
    NSString *cur = str(current);
    void (^work)(void) = ^{
        [NSApp activateIgnoringOtherApps:YES];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = @"Nudge interval";
        alert.informativeText = @"Enter seconds (45) or a duration such as 90s, 3m or 1h30m. Between 5 seconds and 24 hours.";
        [alert addButtonWithTitle:@"OK"];
        [alert addButtonWithTitle:@"Cancel"];
        NSTextField *field = [[NSTextField alloc] initWithFrame:NSMakeRect(0, 0, 240, 24)];
        field.stringValue = cur;
        alert.accessoryView = field;
        alert.window.initialFirstResponder = field;
        if ([alert runModal] == NSAlertFirstButtonReturn) {
            result = strdup([field.stringValue UTF8String]);
        }
    };
    if ([NSThread isMainThread]) {
        work();
    } else {
        dispatch_sync(dispatch_get_main_queue(), work);
    }
    return result;
}

void mb_alert(const char *title, const char *message) {
    NSString *t = str(title);
    NSString *m = str(message);
    onMain(^{
        [NSApp activateIgnoringOtherApps:YES];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = t;
        alert.informativeText = m;
        [alert addButtonWithTitle:@"OK"];
        [alert runModal];
    });
}

int mb_is_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

int mb_request_accessibility(void) {
    NSDictionary *options = @{ (__bridge id)kAXTrustedCheckOptionPrompt: @YES };
    return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)options) ? 1 : 0;
}
