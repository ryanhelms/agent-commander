//go:build darwin && cgo

#include "status_watch_darwin.h"
#include "_cgo_export.h"
#include <Security/SecKeychain.h>
#include <dispatch/dispatch.h>

CFMutableArrayRef harness_status_paths(void) {
    return CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks);
}

Boolean harness_status_append_path(CFMutableArrayRef paths, const char *path) {
    CFStringRef string = CFStringCreateWithFileSystemRepresentation(NULL, path);
    if (string == NULL) {
        return false;
    }
    CFArrayAppendValue(paths, string);
    CFRelease(string);
    return true;
}

static void filesystem_changed(ConstFSEventStreamRef stream, void *context, size_t count,
                               void *paths, const FSEventStreamEventFlags flags[],
                               const FSEventStreamEventId ids[]) {
    if (count != 0) {
        harnessStatusChanged((uintptr_t)context);
    }
}

FSEventStreamRef harness_status_create_stream(CFArrayRef paths, uintptr_t id) {
    FSEventStreamContext context = {.info = (void *)id};
    FSEventStreamRef stream = FSEventStreamCreate(
        NULL, filesystem_changed, &context, paths, kFSEventStreamEventIdSinceNow, 0.1,
        kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagWatchRoot |
            kFSEventStreamCreateFlagNoDefer);
    if (stream == NULL) {
        return NULL;
    }
    dispatch_queue_t queue = dispatch_queue_create("harness.status.fsevents", DISPATCH_QUEUE_SERIAL);
    FSEventStreamSetDispatchQueue(stream, queue);
    dispatch_release(queue);
    return stream;
}

// Security's Keychain event API is deprecated. Its callback supplies an event
// and item metadata, both discarded here. Only the subscription ID goes to Go.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"

static OSStatus keychain_changed(SecKeychainEvent event, SecKeychainCallbackInfo *info,
                                 void *context) {
    harnessStatusChanged((uintptr_t)context);
    return errSecSuccess;
}

static void stop_keychain_loop(void *context) {
    CFRunLoopStop(CFRunLoopGetCurrent());
}

OSStatus harness_status_keychain_start(CFRunLoopRef loop, uintptr_t id, CFRunLoopSourceRef *source) {
    // A source keeps the registration thread's loop alive and lets Close
    // request a stop even before CFRunLoopRun has begun.
    CFRunLoopSourceContext stop = {.perform = stop_keychain_loop};
    *source = CFRunLoopSourceCreate(NULL, 0, &stop);
    if (*source == NULL) {
        return errSecAllocate;
    }

    OSStatus status = SecKeychainAddCallback(
        keychain_changed,
        kSecAddEventMask | kSecDeleteEventMask | kSecUpdateEventMask |
            kSecLockEventMask | kSecUnlockEventMask | kSecPasswordChangedEventMask |
            kSecDefaultChangedEventMask | kSecKeychainListChangedMask,
        (void *)id);
    if (status != errSecSuccess) {
        CFRelease(*source);
        *source = NULL;
        return status;
    }
    CFRetain(loop);
    CFRunLoopAddSource(loop, *source, kCFRunLoopDefaultMode);
    return errSecSuccess;
}

void harness_status_keychain_run(CFRunLoopSourceRef source) {
    CFRunLoopRun();
    SecKeychainRemoveCallback(keychain_changed);
    CFRunLoopSourceInvalidate(source);
}

#pragma clang diagnostic pop

void harness_status_keychain_stop(CFRunLoopRef loop, CFRunLoopSourceRef source) {
    CFRunLoopSourceSignal(source);
    CFRunLoopWakeUp(loop);
}
