//go:build darwin && cgo

#include "status_watch_darwin.h"
#include "_cgo_export.h"
#include <Security/SecKeychain.h>
#include <dispatch/dispatch.h>
#include <errno.h>
#include <fcntl.h>
#include <stdlib.h>
#include <sys/stat.h>
#include <unistd.h>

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

struct harness_status_vnode {
    dispatch_source_t source;
    dispatch_semaphore_t lifecycle;
    int fd;
    uintptr_t id;
};

static void vnode_registered(void *context) {
    harness_status_vnode *vnode = context;
    dispatch_semaphore_signal(vnode->lifecycle);
}

static void vnode_changed(void *context) {
    harness_status_vnode *vnode = context;
    harnessStatusChanged(vnode->id);
}

static void vnode_closed(void *context) {
    harness_status_vnode *vnode = context;
    dispatch_semaphore_t lifecycle = vnode->lifecycle;
    close(vnode->fd);
    free(vnode);
    dispatch_semaphore_signal(lifecycle);
    dispatch_release(lifecycle);
}

int harness_status_vnode_start(const char *path, Boolean directory, uintptr_t id,
                               harness_status_vnode **result, uint64_t *device, uint64_t *inode) {
    // O_EVTONLY allows notifications without opening credentials for reading.
    int fd = open(path, O_EVTONLY | O_CLOEXEC | O_NONBLOCK);
    if (fd < 0) {
        return errno;
    }
    struct stat info;
    if (fstat(fd, &info) != 0) {
        int error = errno;
        close(fd);
        return error;
    }
    if (directory ? !S_ISDIR(info.st_mode) : !S_ISREG(info.st_mode)) {
        close(fd);
        return ENOENT; // The path changed types while being opened.
    }
    harness_status_vnode *vnode = calloc(1, sizeof(*vnode));
    if (vnode == NULL) {
        close(fd);
        return ENOMEM;
    }
    vnode->lifecycle = dispatch_semaphore_create(0);
    if (vnode->lifecycle == NULL) {
        close(fd);
        free(vnode);
        return ENOMEM;
    }
    unsigned long flags = DISPATCH_VNODE_WRITE | DISPATCH_VNODE_EXTEND | DISPATCH_VNODE_ATTRIB |
        DISPATCH_VNODE_RENAME | DISPATCH_VNODE_DELETE | DISPATCH_VNODE_REVOKE;
    vnode->source = dispatch_source_create(DISPATCH_SOURCE_TYPE_VNODE, (uintptr_t)fd, flags,
                                           dispatch_get_global_queue(QOS_CLASS_UTILITY, 0));
    if (vnode->source == NULL) {
        close(fd);
        dispatch_release(vnode->lifecycle);
        free(vnode);
        return ENOMEM;
    }
    vnode->id = id;
    vnode->fd = fd;
    dispatch_set_context(vnode->source, vnode);
    dispatch_source_set_registration_handler_f(vnode->source, vnode_registered);
    dispatch_source_set_event_handler_f(vnode->source, vnode_changed);
    dispatch_source_set_cancel_handler_f(vnode->source, vnode_closed);
    *device = (uint64_t)info.st_dev;
    *inode = (uint64_t)info.st_ino;
    *result = vnode;
    dispatch_activate(vnode->source);
    // The monitor scans after SetCredentials returns. Arm the kernel source
    // first so a change during the scan is observed.
    dispatch_semaphore_wait(vnode->lifecycle, DISPATCH_TIME_FOREVER);
    return 0;
}

void harness_status_vnode_stop(harness_status_vnode *vnode) {
    dispatch_source_t source = vnode->source;
    dispatch_semaphore_t lifecycle = vnode->lifecycle;
    // The cancellation handler owns the context and closes the descriptor
    // after the last callback. Keep a separate reference for this waiter.
    dispatch_retain(lifecycle);
    dispatch_source_cancel(source);
    dispatch_semaphore_wait(lifecycle, DISPATCH_TIME_FOREVER);
    dispatch_release(source);
    dispatch_release(lifecycle);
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
