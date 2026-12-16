#ifndef BH_CURSOR_DARWIN_H
#define BH_CURSOR_DARWIN_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

int bh_cursor_current_shape(char *out_buf, size_t out_cap);

#ifdef __cplusplus
}
#endif

#endif
