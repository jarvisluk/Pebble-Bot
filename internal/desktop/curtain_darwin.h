#ifndef BH_CURTAIN_DARWIN_H
#define BH_CURTAIN_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

int bh_curtain_set(uint32_t displayID, int enabled, float *savedBrightness);

#ifdef __cplusplus
}
#endif

#endif
