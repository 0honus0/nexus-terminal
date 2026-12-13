#include "nexus.h"
#include <string.h>

static int call(const char *method, const uint8_t *input, size_t size, nexus_buffer *out) {
    static char registration[] = "{\"schemaVersion\":1,\"pluginId\":\"" PLUGIN_ID "\","
                                 "\"version\":\"" VERSION "\",\"methods\":[\"http.handle\",\"rpc.handle\"]}";
    static char response[] = "{\"status\":200,\"body\":{\"version\":\"" VERSION "\"}}";
    static char ready[] = "{\"status\":200,\"body\":{\"ready\":true}}";
    char *text = response;
    if (strcmp(method, "plugin.register") == 0) text = registration;
    if (strcmp(method, "rpc.handle") == 0) text = ready;
    *out = (nexus_buffer){text, strlen(text)};
    return 0;
}

static void release(void *ptr, size_t size) {}

static void shutdown(void) {}

int nexus_plugin_reset(void) {
    return 0;
}

int nexus_plugin_init(const nexus_host_api *host, nexus_plugin_api *api) {
    *api = (nexus_plugin_api){NEXUS_ABI_VERSION, call, release, shutdown};
    return 0;
}
