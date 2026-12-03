#ifndef AC_BROKER_DIAGNOSTIC_BRIDGE_H
#define AC_BROKER_DIAGNOSTIC_BRIDGE_H

typedef struct ac_probe ac_probe;
ac_probe *ac_probe_start(void);
int ac_probe_wait(ac_probe *, int milliseconds);
void ac_probe_close(ac_probe *);

#endif
