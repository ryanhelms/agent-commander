#import <Foundation/Foundation.h>
#import <Security/Security.h>
#include <stdlib.h>
#include <time.h>
#include <unistd.h>
#include "bridge.h"

@protocol BrokerHandshake
- (void)handshake:(NSInteger)version nonce:(NSString *)nonce reply:(void (^)(NSInteger, NSString *, int32_t))reply;
@end

static uint64_t ac_now(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) return UINT64_MAX;
    return (uint64_t)ts.tv_sec * 1000000000ULL + (uint64_t)ts.tv_nsec;
}

@interface ACDiagnostic : NSObject
@property(nonatomic, strong) NSXPCConnection *connection;
@property(nonatomic, strong) NSLock *lock;
@property(nonatomic, strong) dispatch_semaphore_t done;
@property uint64_t deadline;
@property int outcome;
- (void)finish:(int)value;
@end

@implementation ACDiagnostic
- (instancetype)init {
    if ((self = [super init])) {
        _lock = [NSLock new];
        _done = dispatch_semaphore_create(0);
        uint64_t now = ac_now();
        _deadline = now > UINT64_MAX - 5000000000ULL ? 0 : now + 5000000000ULL;
    }
    return self;
}
- (void)finish:(int)value {
    [_lock lock];
    if (_outcome == 0) {
        _outcome = ac_now() >= _deadline ? 2 : value;
        dispatch_semaphore_signal(_done);
    }
    [_lock unlock];
}
@end

struct ac_probe { void *object; };

// SecCodeCopySigningInformation accepts SecCodeRef in its C API. The first
// read rejects unsigned/ad-hoc data only. It grants nothing before the actual
// dynamic signature validation and identical second read.
static NSString *ac_facts(SecCodeRef code) {
    CFDictionaryRef raw = NULL;
    if (SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &raw) != errSecSuccess || !raw) return nil;
    NSDictionary *info = CFBridgingRelease(raw);
    id identifier = info[(__bridge NSString *)kSecCodeInfoIdentifier];
    id team = info[(__bridge NSString *)kSecCodeInfoTeamIdentifier];
    id certs = info[(__bridge NSString *)kSecCodeInfoCertificates];
    id cms = info[(__bridge NSString *)kSecCodeInfoCMS];
    if (![identifier isKindOfClass:NSString.class] || ![identifier isEqualToString:@"local.agentcommander.service"] ||
        ![team isKindOfClass:NSString.class] || [team length] != 10 ||
        ![certs isKindOfClass:NSArray.class] || [certs count] == 0 ||
        ![cms isKindOfClass:NSData.class] || [cms length] == 0) return nil;
    NSCharacterSet *invalid = [[NSCharacterSet characterSetWithCharactersInString:@"ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"] invertedSet];
    if ([team rangeOfCharacterFromSet:invalid].location != NSNotFound) return nil;
    return team;
}

static NSString *ac_product_requirement(void) {
    SecCodeRef code = NULL;
    if (SecCodeCopySelf(kSecCSDefaultFlags, &code) != errSecSuccess || !code) return nil;
    NSString *before = ac_facts(code);
    if (!before) { CFRelease(code); return nil; }
    SecRequirementRef requirement = NULL;
    OSStatus status = SecRequirementCreateWithString(CFSTR("anchor apple generic"), kSecCSDefaultFlags, &requirement);
    if (status != errSecSuccess || !requirement) {
        if (requirement) CFRelease(requirement);
        CFRelease(code);
        return nil;
    }
    status = SecCodeCheckValidity(code, kSecCSDefaultFlags, requirement);
    if (requirement) CFRelease(requirement);
    NSString *after = status == errSecSuccess ? ac_facts(code) : nil;
    CFRelease(code);
    if (!after || ![before isEqualToString:after]) return nil;
    return [NSString stringWithFormat:@"anchor apple generic and certificate leaf[subject.OU] = \"%@\" and identifier \"local.agentcommander.broker\"", after];
}

static ac_probe *ac_open(NSString *name, NSString *requirement, BOOL embedded, NSInteger version) {
    ACDiagnostic *state = [ACDiagnostic new];
    if (state.deadline == 0) return NULL;
    state.connection = embedded ? [[NSXPCConnection alloc] initWithServiceName:name] :
        [[NSXPCConnection alloc] initWithMachServiceName:name options:NSXPCConnectionPrivileged];
    state.connection.remoteObjectInterface = [NSXPCInterface interfaceWithProtocol:@protocol(BrokerHandshake)];
    [state.connection setCodeSigningRequirement:requirement];
    __weak ACDiagnostic *weakState = state;
    state.connection.interruptionHandler = ^{ [weakState finish:2]; };
    state.connection.invalidationHandler = ^{ [weakState finish:2]; };
    [state.connection resume];
    id<BrokerHandshake> remote = [state.connection remoteObjectProxyWithErrorHandler:^(NSError *error) { (void)error; [weakState finish:2]; }];
    if (!remote) { [state.connection invalidate]; return NULL; }
    // This first request is deliberately non-secret: XPC's incoming peer
    // requirement does not prove the receiver before the outgoing message.
    NSString *nonce = [[[NSUUID UUID] UUIDString] stringByReplacingOccurrencesOfString:@"-" withString:@""].lowercaseString;
    [remote handshake:version nonce:nonce reply:^(NSInteger returned, NSString *echoed, int32_t pid) {
        [weakState finish:returned == 1 && [echoed isEqualToString:nonce] && pid > 0 && pid != getpid() ? 1 : 2];
    }];
    ac_probe *handle = calloc(1, sizeof(*handle));
    if (!handle) { [state.connection invalidate]; return NULL; }
    handle->object = (__bridge_retained void *)state;
    return handle;
}

ac_probe *ac_probe_start(void) {
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            NSString *requirement = ac_product_requirement();
            if (requirement) return ac_open(@"local.agentcommander.broker", requirement, NO, 1);
        }
        return NULL;
    }
}

int ac_probe_wait(ac_probe *handle, int milliseconds) {
    if (!handle || milliseconds < 0 || milliseconds > 1000) return 2;
    @autoreleasepool {
        ACDiagnostic *state = (__bridge ACDiagnostic *)handle->object;
        (void)dispatch_semaphore_wait(state.done, dispatch_time(DISPATCH_TIME_NOW, (int64_t)milliseconds * NSEC_PER_MSEC));
        [state.lock lock];
        int outcome = state.outcome;
        [state.lock unlock];
        return outcome;
    }
}

void ac_probe_close(ac_probe *handle) {
    if (!handle) return;
    @autoreleasepool {
        ACDiagnostic *state = CFBridgingRelease(handle->object);
        state.connection.interruptionHandler = nil;
        state.connection.invalidationHandler = nil;
        [state.connection invalidate];
        free(handle);
    }
}
