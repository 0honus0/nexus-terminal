#ifndef NEXUS_PLUGIN_H
#define NEXUS_PLUGIN_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define NEXUS_ABI_VERSION 1
#define NEXUS_LOGIN_STATUS "login.status"
#define NEXUS_LOGIN_HANDLE "login.handle"
#define NEXUS_METHOD_MAX 128
#define NEXUS_BUFFER_MAX (4 * 1024 * 1024)
/* All integers below are little-endian u32. Control metadata is UTF-8 JSON.
 * pull: request id (empty for RPC) -> one EOF byte followed by raw data.
 * push: one raw block per response turn -> {}.
 * pipe (Linux): request id -> owned fd. Read [length][bytes] until length=0.
 * plugin.stream: [metadata length][metadata][bytes] in both directions. */
#define NEXUS_STREAM_PULL "stream.pull"
#define NEXUS_STREAM_PUSH "stream.push"
#define NEXUS_STREAM_PIPE "stream.pipe"
#define NEXUS_PLUGIN_STREAM "plugin.stream"

/* Bytes are borrowed for the duration of a call. Return 0 for a valid
 * response. The caller releases any non-NULL result using the supplying
 * side's free_buffer, even on error. A method is a nonempty NUL-terminated
 * string of at most NEXUS_METHOD_MAX bytes excluding the terminator. */
typedef struct {
    void *ptr;
    size_t len;
} nexus_buffer;

typedef int (*nexus_host_call_fn)(void *, const char *, const uint8_t *, size_t, nexus_buffer *);
typedef void (*nexus_host_free_fn)(void *, size_t);

typedef struct {
    uint32_t abi_version;
    void *host_ctx;
    nexus_host_call_fn call;
    nexus_host_free_fn free_buffer;
} nexus_host_api;

typedef int (*nexus_plugin_call_fn)(const char *, const uint8_t *, size_t, nexus_buffer *);
typedef void (*nexus_plugin_free_fn)(void *, size_t);
typedef void (*nexus_plugin_shutdown_fn)(void);

typedef struct {
    uint32_t abi_version;
    nexus_plugin_call_fn call;
    nexus_plugin_free_fn free_buffer;
    nexus_plugin_shutdown_fn shutdown;
} nexus_plugin_api;

/* Both tables are borrowed during initialization. Copy the host table by
 * value and pass its opaque host_ctx back unchanged. Calls may be concurrent.
 * Host calls must be synchronous on the thread executing the plugin entry.
 * A worker, including one started by an earlier request, has no callback scope.
 * If initialization fails the plugin releases its own resources. The optional
 * shutdown runs once after calls drain and callbacks are disabled. */
int nexus_plugin_init(const nexus_host_api *host, nexus_plugin_api *plugin);

/* Optional export for reusable images. Called only after shutdown, without
 * host callbacks. Return 0 ONLY after all workers have terminated and all
 * instance state has been cleared. The loader may then initialize the same
 * image with a new host table. Absence or any failure retires this image. */
int nexus_plugin_reset(void);

#ifdef __cplusplus
}
#endif
#endif
