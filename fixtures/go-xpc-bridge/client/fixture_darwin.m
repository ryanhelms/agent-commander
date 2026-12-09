// Compiled only in the separate disposable fixture program, never imported by
// the product package. It exercises the same native connection implementation.
#import "../../../internal/brokertransport/bridge_darwin.m"

ac_probe *ac_fixture_start(const char *name, const char *hash, int version) {
    @autoreleasepool {
        NSString *service = [NSString stringWithUTF8String:name];
        NSString *digest = [NSString stringWithUTF8String:hash];
        if (![service hasPrefix:@"local.agentcommander.fixture."] || digest.length != 40) return NULL;
        NSCharacterSet *invalid = [[NSCharacterSet characterSetWithCharactersInString:@"0123456789abcdef"] invertedSet];
        if ([digest rangeOfCharacterFromSet:invalid].location != NSNotFound) return NULL;
        return ac_open(service, [NSString stringWithFormat:@"cdhash H\"%@\"", digest], YES, version);
    }
}
