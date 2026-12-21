#include "nexus.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static nexus_host_api api;
static int initialized;

#ifdef LATE_WORKER
#include <pthread.h>
static pthread_t worker;
static pthread_mutex_t gate = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t ready = PTHREAD_COND_INITIALIZER;
static int released;
static int worker_result;

static void *late_call(void *unused) {
    pthread_mutex_lock(&gate);
    while (!released) pthread_cond_wait(&ready, &gate);
    pthread_mutex_unlock(&gate);
    nexus_buffer result = {0};
    worker_result = api.call(api.host_ctx, "late", NULL, 0, &result);
    if (result.ptr) api.free_buffer(result.ptr, result.len);
    return NULL;
}
#endif

static int call(const char *method, const uint8_t *data, size_t size, nexus_buffer *out) {
#ifdef LATE_WORKER
    if (!strcmp(method, "start")) {
        return pthread_create(&worker, NULL, late_call, NULL);
    }
    if (!strcmp(method, "next")) {
        pthread_mutex_lock(&gate);
        released = 1;
        pthread_cond_signal(&ready);
        pthread_mutex_unlock(&gate);
        if (pthread_join(worker, NULL) || !worker_result) return -1;
    }
#endif
    if (!strcmp(method, "bad-result")) {
        out->len = 1;
        return 0;
    }
    if (!strcmp(method, "huge-result")) {
        out->ptr = malloc(1);
        out->len = NEXUS_BUFFER_MAX + 1;
        return 0;
    }
    if (!strcmp(method, "bad-request")) {
        return api.call(api.host_ctx, "bad", NULL, 1, out);
    }
    return api.call(api.host_ctx, method, data, size, out);
}

static void release(void *ptr, size_t size) {
    api.free_buffer(ptr, size);
}

static void shutdown(void) {
    nexus_buffer out = {0};
    int rc = api.call(api.host_ctx, "late", NULL, 0, &out);
    FILE *f = fopen(MARKER, "a");
    if (f) {
        fputc(rc ? 'x' : '!', f);
        fclose(f);
    }
}

#ifndef OMIT_SYMBOL
int nexus_plugin_init(const nexus_host_api *host, nexus_plugin_api *plugin) {
    if (initialized++ || host->abi_version != NEXUS_ABI_VERSION) return 1;
    api = *host;
    *plugin = (nexus_plugin_api){NEXUS_ABI_VERSION, call, release, shutdown};
#ifdef WAIT_INIT
    nexus_buffer out = {0};
    return api.call(api.host_ctx, "wait", NULL, 0, &out);
#elif defined(FAIL_INIT)
    return 1;
#elif defined(BAD_ABI)
    plugin->abi_version++;
#elif defined(BAD_TABLE)
    plugin->free_buffer = NULL;
#endif
    return 0;
}
#endif

#ifdef REUSABLE
int nexus_plugin_reset(void) {
    if (initialized != 1) return 1;
    memset(&api, 0, sizeof(api));
#ifdef FAIL_RESET
    return 1;
#elif !defined(FAIL_REINIT)
    initialized = 0;
#endif
    return 0;
}
#endif
