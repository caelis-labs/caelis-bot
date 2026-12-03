#include <stdint.h>
enum { BotSystemDidWake = 25 };
typedef struct { double x,y,width,height; } BotRect;
void *bot_create(void *pet, void *bubble, void *history, void *prop, uintptr_t handle, unsigned char *icon, int iconLength);
void bot_bubble(void *host, int visible);
void bot_tasks(void *host, char *json);
void bot_task_failure(void *host, char *message);
void bot_task_opening(void *host, char *identifier, char *message);
int bot_screens(BotRect *rects, int capacity);
void bot_apply(void *host, double x, double y, double scale, int visible);
int bot_prepare_window_recall(void *host);
int bot_window_open(void *window);
void bot_window_display(void *window, int mode);
int bot_window_visible(void *window);
int bot_window_can_hide(void *window);
int bot_window_pet_can_hide(void *window);
void bot_close_context_window(void *history, void *settings);
int bot_system_termination(void);
void bot_sync_dock(void *history, void *settings, int opening);
int bot_install_app_icon(unsigned char *bytes, int length);
void bot_mask(void *host, unsigned char *mask, int length);
void bot_destroy(void *host);

void bot_expand_bubble(void *host, int expanded);
void bot_bubble_height(void *host, int height);

void bot_gesture(void *host, char *action);
void bot_notify(void *host, char *identifier, char *title, char *body, int reminder);
void bot_dismiss_notification(void *host, char *identifier);
int bot_notification_status(void *host);
void bot_configure_notifications(void *host);
int bot_trash_path(char *path);

void bot_style_settings(void *window);
void bot_clamp_context_window(void *window);
void bot_resize_context_window(void *window, int width, int height);
void bot_artifact_preview_toolbar_install(void *window);
void bot_artifact_preview_toolbar_selection(void *window, const char *identifier, const char *filename);
void bot_artifact_preview_toolbar_language(void *window, const char *open, const char *more, const char *save, const char *path, const char *content, const char *reveal);

void bot_activity(void *host, char *activity);

char *bot_context(void *host);
void bot_plane_ready(void *host, int ready);
int bot_launch_plane(void *host, char *id, double x, double y);
void bot_finish_plane(void *host, char *id, int completed);

int bot_shortcut(void *host, char *key, int flags, int enabled, int tasks);
void bot_capture_enabled(void *host,int enabled);
void bot_capture_include_bot(void *host,int includeBot);
void bot_toggle_tasks(void *host);

char *bot_preferred_languages(void);
void bot_language(void *host, char *json);

void bot_task_display(void *host, int mode);

void bot_task_transitions(void *pointer,char *data);

void bot_context_navigation(void *window, int settings, int enabled, const char *label);
void bot_capture_menu_add(void *menu, void *target, int enabled, const char *label);
void bot_capture_menu_enabled(void *menu, int enabled);
