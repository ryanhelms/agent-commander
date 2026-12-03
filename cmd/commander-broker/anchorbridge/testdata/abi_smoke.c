#include "../anchor.h"
#include <unistd.h>

// Non-secret ABI smoke test. Never open the real anchor from a root process.
int main(void) {
    uint64_t handle = 99;
    if (geteuid() == 0) return 77;
    if (ACBrokerAnchorOpen(0) != AC_BROKER_ANCHOR_INVALID) return 1;
    if (ACBrokerAnchorValidate(0) != AC_BROKER_ANCHOR_INVALID) return 2;
    if (ACBrokerAnchorClose(0) != AC_BROKER_ANCHOR_INVALID) return 3;
    if (ACBrokerAnchorOpen(&handle) != AC_BROKER_ANCHOR_UNAVAILABLE || handle != 0) return 4;
    return 0;
}
