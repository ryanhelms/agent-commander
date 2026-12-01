#ifndef HARNESS_STATUS_WATCH_DARWIN_H
#define HARNESS_STATUS_WATCH_DARWIN_H

#include <stdint.h>
#include <CoreServices/CoreServices.h>
#include <Security/SecBase.h>

CFMutableArrayRef harness_status_paths(void);
Boolean harness_status_append_path(CFMutableArrayRef paths, const char *path);
FSEventStreamRef harness_status_create_stream(CFArrayRef paths, uintptr_t id);

typedef struct harness_status_vnode harness_status_vnode;
int harness_status_vnode_start(const char *path, Boolean directory, uintptr_t id,
                               harness_status_vnode **vnode, uint64_t *device, uint64_t *inode);
void harness_status_vnode_stop(harness_status_vnode *vnode);

OSStatus harness_status_keychain_start(CFRunLoopRef loop, uintptr_t id, CFRunLoopSourceRef *source);
void harness_status_keychain_run(CFRunLoopSourceRef source);
void harness_status_keychain_stop(CFRunLoopRef loop, CFRunLoopSourceRef source);

#endif
