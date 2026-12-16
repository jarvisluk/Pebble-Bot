#ifndef BH_AUDIO_DARWIN_H
#define BH_AUDIO_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

void *bh_audio_start(uintptr_t handle, uint32_t sampleRate, int channels, char **errOut);
void bh_audio_stop(void *ctx);

#ifdef __cplusplus
}
#endif

#endif
