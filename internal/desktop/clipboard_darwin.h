#ifndef BH_CLIPBOARD_DARWIN_H
#define BH_CLIPBOARD_DARWIN_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

int64_t bh_clipboard_change_count(void);
int bh_clipboard_get_text(size_t max_bytes, char **out_buf, size_t *out_len);
int bh_clipboard_set_text(const char *data, size_t len);
int bh_clipboard_get_png(size_t max_bytes, unsigned char **out_buf, size_t *out_len);
int bh_clipboard_set_png(const unsigned char *data, size_t len);

#ifdef __cplusplus
}
#endif

#endif
