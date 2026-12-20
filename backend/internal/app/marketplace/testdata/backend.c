#include "nexus.h"
#include <string.h>

#ifdef TEST_LOGIN
static nexus_host_api callbacks;
#define LOGIN_METHODS ",\"login.handle\",\"login.status\""
#else
#define LOGIN_METHODS ""
#endif

static int call(const char *method, const uint8_t *input, size_t size, nexus_buffer *out) {
    static char registration[] = "{\"schemaVersion\":1,\"pluginId\":\"" PLUGIN_ID "\","
                                 "\"version\":\"" VERSION "\",\"methods\":[\"http.handle\",\"rpc.handle\"" LOGIN_METHODS "]}";
    static char response[] = "{\"status\":200,\"body\":{\"version\":\"" VERSION "\"}}";
    static char ready[] = "{\"status\":200,\"body\":{\"ready\":true}}";
#ifdef TEST_LOGIN
    if (!strcmp(method, "http.handle") || !strcmp(method, NEXUS_LOGIN_STATUS)) {
        nexus_buffer account = {0};
        if (!callbacks.call(callbacks.host_ctx, "auth.account", (const uint8_t *)"{}", 2, &account))
            callbacks.free_buffer(account.ptr, account.len);
    }
#endif
    char *text = response;
    if (strcmp(method, "plugin.register") == 0) text = registration;
    if (strcmp(method, NEXUS_LOGIN_STATUS) == 0) text = ready;
    *out = (nexus_buffer){text, strlen(text)};
    return 0;
}

static void release(void *ptr, size_t size) {}

static void shutdown(void) {}

int nexus_plugin_reset(void) {
    return 0;
}

int nexus_plugin_init(const nexus_host_api *host, nexus_plugin_api *api) {
#ifdef TEST_LOGIN
    callbacks = *host;
#endif
    *api = (nexus_plugin_api){NEXUS_ABI_VERSION, call, release, shutdown};
    return 0;
}
