// Native macOS menu bar item for keepawake-jiggler.
//
// The menu is fixed; Go decides what each item means. Items are identified by
// the strings in menubar.go (idPause, "interval:<seconds>", "key:<name>", ...).

#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

#include "menubar_darwin.h"
#include "_cgo_export.h"

static NSStatusItem *gItem;
static NSMenu *gMenu;
static id gTarget;

@interface MBTarget : NSObject <NSApplicationDelegate>
- (void)clicked:(NSMenuItem *)sender;
@end

@implementation MBTarget

- (void)clicked:(NSMenuItem *)sender {
    id ident = sender.representedObject;
    if ([ident isKindOfClass:[NSString class]]) {
        goMenuClicked((char *)[(NSString *)ident UTF8String]);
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

static void addSubmenu(NSMenu *menu, NSString *title, NSArray<NSArray<NSString *> *> *rows) {
    NSMenuItem *parent = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
    NSMenu *sub = [[NSMenu alloc] initWithTitle:title];
    sub.autoenablesItems = NO;
    for (NSArray<NSString *> *row in rows) {
        addItem(sub, row[0], row[1], @"");
    }
    parent.submenu = sub;
    [menu addItem:parent];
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
        NSString *tip = tooltip ? ([NSString stringWithUTF8String:tooltip] ?: @"") : @"";

        [NSApplication sharedApplication];
        // Accessory = no Dock icon and no app menu, only the status item.
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        gTarget = [[MBTarget alloc] init];
        [NSApp setDelegate:gTarget];

        gMenu = [[NSMenu alloc] initWithTitle:@"keepawake-jiggler"];
        gMenu.autoenablesItems = NO;

        NSMenuItem *status = [[NSMenuItem alloc] initWithTitle:@"Starting…" action:nil keyEquivalent:@""];
        status.representedObject = @"status";
        status.enabled = NO;
        [gMenu addItem:status];
        addItem(gMenu, @"Pause", @"pause", @"");
        [gMenu addItem:[NSMenuItem separatorItem]];

        addSubmenu(gMenu, @"Interval", @[
            @[@"30 seconds", @"interval:30"],
            @[@"1 minute",   @"interval:60"],
            @[@"2 minutes",  @"interval:120"],
            @[@"5 minutes",  @"interval:300"],
        ]);
        addSubmenu(gMenu, @"Key", @[
            @[@"Control", @"key:ctrl"],
            @[@"Shift",   @"key:shift"],
            @[@"F16",     @"key:f16"],
            @[@"F17",     @"key:f17"],
            @[@"F18",     @"key:f18"],
            @[@"F19",     @"key:f19"],
        ]);
        [gMenu addItem:[NSMenuItem separatorItem]];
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
    NSString *i = ident ? [NSString stringWithUTF8String:ident] : nil;
    NSString *t = title ? ([NSString stringWithUTF8String:title] ?: @"") : @"";
    if (!i) {
        return;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        NSMenuItem *item = findItem(gMenu, i);
        if (item) {
            item.title = t;
        }
    });
}

void mb_set_checked(const char *ident, int on) {
    NSString *i = ident ? [NSString stringWithUTF8String:ident] : nil;
    if (!i) {
        return;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        NSMenuItem *item = findItem(gMenu, i);
        if (item) {
            item.state = on ? NSControlStateValueOn : NSControlStateValueOff;
        }
    });
}

void mb_set_visible(int visible) {
    dispatch_async(dispatch_get_main_queue(), ^{
        gItem.visible = (visible != 0);
    });
}

void mb_set_dimmed(int dimmed) {
    dispatch_async(dispatch_get_main_queue(), ^{
        gItem.button.appearsDisabled = (dimmed != 0);
    });
}

int mb_is_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

int mb_request_accessibility(void) {
    NSDictionary *options = @{ (__bridge id)kAXTrustedCheckOptionPrompt: @YES };
    return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)options) ? 1 : 0;
}
