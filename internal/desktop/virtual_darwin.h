#ifndef BH_VIRTUAL_DARWIN_H
#define BH_VIRTUAL_DARWIN_H

#include <stdint.h>
#include <sys/types.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    int32_t pid;
    uint32_t window_id;
    char app_name[256];
    char title[512];
    double orig_x;
    double orig_y;
    double orig_w;
    double orig_h;
    double new_x;
    double new_y;
    double new_w;
    double new_h;
} BHBorrowedWindow;

int bh_vdisplay_supported(void);
void *bh_vdisplay_create(const char *name, int width, int height, int hiDPI, uint32_t *outDisplayID, char **errOut);
int bh_vdisplay_resize(void *handle, int width, int height, int hiDPI, char **errOut);
void bh_vdisplay_destroy(void *handle);
int bh_vdisplay_bounds(uint32_t displayID, double *x, double *y, double *w, double *h, int *pw, int *ph);
int bh_vdisplay_has_windows(uint32_t displayID);

int bh_window_borrow_to_display(
    const char *appName,
    uint32_t targetWindowID,
    uint32_t displayID,
    BHBorrowedWindow *outInfo,
    char **errOut
);

int bh_window_restore(
    int32_t pid,
    uint32_t windowID,
    double origX,
    double origY,
    double origW,
    double origH,
    char **errOut
);

#ifdef __cplusplus
}
#endif

#endif
