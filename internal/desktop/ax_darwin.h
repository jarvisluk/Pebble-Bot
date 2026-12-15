#ifndef BH_AX_DARWIN_H
#define BH_AX_DARWIN_H

#include <stdint.h>

// Returns 1 if Accessibility permission is granted, 0 otherwise.
int bh_ax_is_trusted(void);

// Returns a newly allocated JSON string listing running GUI applications.
// Caller must free() the returned string and err_out (if non-NULL).
char *bh_ax_list_apps_json(char **err_out);

// Returns a newly allocated JSON string listing visible windows (filtered by app_name if non-empty).
char *bh_ax_list_windows_json(const char *app_name, char **err_out);

// Traverses the AX tree of the target app/pid/window and returns JSON for AXNode + resolved metadata.
char *bh_ax_snapshot_json(const char *app_name, int32_t pid, uint32_t window_id, int max_depth, int max_nodes, char **err_out);

// Resolves element by PID + child index path and performs action_name (e.g. "AXPress").
// Returns 1 on success, 0 on failure.
int bh_ax_perform_action(int32_t pid, const int32_t *path, int path_len, const char *action_name, char **err_out);

// Resolves element by PID + child index path and sets kAXValueAttribute to UTF-8 string value.
int bh_ax_set_value(int32_t pid, const int32_t *path, int path_len, const char *value, char **err_out);

// Resolves element by PID + child index path and sets kAXFocusedAttribute = true.
int bh_ax_focus_element(int32_t pid, const int32_t *path, int path_len, char **err_out);

// Dispatches native CGEvent left click(s) at global screen point (x, y).
int bh_ax_click_point(double x, double y, int click_count, char **err_out);

// Dispatches native CGEvent Unicode keyboard input for UTF-8 text.
int bh_ax_type_text(const char *utf8_text, char **err_out);

// Dispatches native CGEvent keyDown/keyUp for a macOS virtual keycode and CGEventFlags mask.
int bh_ax_press_key(uint16_t keycode, uint64_t flags, char **err_out);

// Dispatches native CGEvent scroll wheel at global screen point (x, y).
int bh_ax_scroll_point(double x, double y, int32_t dx, int32_t dy, char **err_out);

// Terminates a running application gracefully by name or bundle ID.
int bh_ax_close_app(const char *app_name, char **err_out);

#endif
