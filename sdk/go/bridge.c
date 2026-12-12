#include "_cgo_export.h"
#include <stdlib.h>
#include <string.h>

#if defined(__linux__) && !defined(__GLIBC__)
#error Nexus ABI 1 currently requires glibc on Linux
#endif

// One activation per shared library. The loader drains all calls before shutdown.
static nexus_host_api host;

static int call(const char *method, const uint8_t *data, size_t len, nexus_buffer *out) {
    if (!out) return -1;
    *out = (nexus_buffer){0};
    if (!host.call || !method || !method[0] ||
        strnlen(method, NEXUS_METHOD_MAX + 1) > NEXUS_METHOD_MAX ||
        len > NEXUS_BUFFER_MAX || (!data && len)) return -1;
    return nexusGoCall((char *)method, (uint8_t *)data, len, out);
}

static void release(void *ptr, size_t len) {
    free(ptr);
}

static void shutdown_plugin(void) {
    nexusGoShutdown();
    host = (nexus_host_api){0};
}

int nexus_plugin_init(const nexus_host_api *api, nexus_plugin_api *plugin) {
    if (!api || !plugin || api->abi_version != NEXUS_ABI_VERSION ||
        !api->call || !api->free_buffer || host.call) return -1;
    host = *api;
    *plugin = (nexus_plugin_api){NEXUS_ABI_VERSION, call, release, shutdown_plugin};
    return 0;
}

int nexus_invoke(const char *method, const uint8_t *data, size_t len, nexus_buffer *out) {
    if (!host.call) return -1;
    return host.call(host.host_ctx, method, data, len, out);
}

void nexus_release(nexus_buffer result) {
    host.free_buffer(result.ptr, result.len);
}
