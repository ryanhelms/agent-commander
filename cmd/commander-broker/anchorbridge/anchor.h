#ifndef AGENT_COMMANDER_BROKER_ANCHOR_H
#define AGENT_COMMANDER_BROKER_ANCHOR_H

#include <stdint.h>

// Internal, unwired prerequisite only. Handles are process-local and carry no
// identity or authority. No raw Go pointer or file descriptor crosses the ABI.
enum {
    AC_BROKER_ANCHOR_OK = 0,
    AC_BROKER_ANCHOR_UNAVAILABLE = 1,
    AC_BROKER_ANCHOR_INVALID = 2,
    AC_BROKER_ANCHOR_UNSUPPORTED = 3,
};

int ACBrokerAnchorOpen(uint64_t *out);
int ACBrokerAnchorValidate(uint64_t handle);
int ACBrokerAnchorClose(uint64_t handle);

#endif
