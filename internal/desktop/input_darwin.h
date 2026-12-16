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
    BH_BTN_LEFT    = 0,
    BH_BTN_RIGHT   = 1,
    BH_BTN_MIDDLE  = 2,
    BH_BTN_BACK    = 3,
    BH_BTN_FORWARD = 4
};

enum {
    BH_SCROLL_UNIT_PIXEL = 0,
    BH_SCROLL_UNIT_LINE  = 1
};

enum {
    BH_POINTER_MOUSE  = 0,
    BH_POINTER_TOUCH  = 1,
    BH_POINTER_PEN    = 2,
    BH_POINTER_ERASER = 3
};

int bh_input_accessibility_trusted(void);
int bh_input_focused_editable(void);
int bh_input_mouse(int action, double x, double y, int button, int clickCount, int64_t eventNumber, int64_t deltaX, int64_t deltaY, uint64_t flags);
int bh_input_mouse_stylus(int action, double x, double y, int button, int clickCount, int64_t eventNumber, int64_t deltaX, int64_t deltaY, uint64_t flags, double pressure, double tiltX, double tiltY, int pointerType);
int bh_input_scroll(int32_t dx, int32_t dy, int unit, uint64_t flags);
int bh_input_key(uint16_t keyCode, int keyDown, uint64_t flags);
int bh_input_flags_changed(uint16_t keyCode, uint64_t flags);
int bh_input_media_key(int mediaKeyType, int keyDown, uint64_t flags);
int bh_input_unicode(const uint16_t *units, int count);

#ifdef __cplusplus
}
#endif

#endif
