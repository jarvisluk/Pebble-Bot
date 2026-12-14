#ifndef BH_INPUT_DARWIN_H
#define BH_INPUT_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

enum {
    BH_MOUSE_MOVE = 0,
    BH_MOUSE_DOWN = 1,
    BH_MOUSE_UP   = 2,
    BH_MOUSE_DRAG = 3
};

enum {
    BH_BTN_LEFT   = 0,
    BH_BTN_RIGHT  = 1,
    BH_BTN_MIDDLE = 2
};

int bh_input_accessibility_trusted(void);
int bh_input_focused_editable(void);
int bh_input_mouse(int action, double x, double y, int button, int clickCount, uint64_t flags);
int bh_input_scroll(int32_t dx, int32_t dy, uint64_t flags);
int bh_input_key(uint16_t keyCode, int keyDown, uint64_t flags);
int bh_input_flags_changed(uint16_t keyCode, uint64_t flags);
int bh_input_unicode(const uint16_t *units, int count);

#ifdef __cplusplus
}
#endif

#endif
