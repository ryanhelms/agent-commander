#ifndef HARNESS_STATUS_WATCH_DARWIN_H
#define HARNESS_STATUS_WATCH_DARWIN_H

#include <stdint.h>
#include <CoreServices/CoreServices.h>
#include <Security/SecBase.h>

CFMutableArrayRef harness_status_paths(void);
Boolean harness_status_append_path(CFMutableArrayRef paths, const char *path);
FSEventStreamRef harness_status_create_stream(CFArrayRef paths, uintptr_t id);

OSStatus harness_status_keychain_start(CFRunLoopRef loop, uintptr_t id, CFRunLoopSourceRef *source);
void harness_status_keychain_run(CFRunLoopSourceRef source);
void harness_status_keychain_stop(CFRunLoopRef loop, CFRunLoopSourceRef source);

#endif
