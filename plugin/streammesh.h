/* StreamMesh server plugin, C interface.
 *
 * Load it with dlopen/dlsym or link with -lstreammesh. Every call is safe from
 * any thread. Load the library after fork(): a forked child cannot use a
 * library that was loaded in its parent.
 */
#ifndef STREAMMESH_H
#define STREAMMESH_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* Results of all functions that return int. */
#define SM_OK 0
#define SM_ERROR -1       /* wrong argument, see sm_error */
#define SM_NO_SERVER -2   /* unknown handle */
#define SM_NO_CHANNEL -3  /* unknown channel */

/* Results of the authorize callback. */
#define SM_ALLOW 0
#define SM_DENY 403        /* device is not authorized */
#define SM_UPGRADE 426     /* app is too old */
#define SM_UNVERIFIED 428  /* key fingerprint must be confirmed first */
#define SM_BUSY 429        /* too many sessions */

/* Asked for every catalog (channel 0) and playback request, and again when a
 * ticket is renewed. request is JSON:
 *   {"device":"...","fingerprint":"...","ip":"...","platform":"ios",
 *    "build":"12","model":"...","channel":101}
 * It is valid only during the call. Calls come from several threads at once.
 * Any other result than the ones above denies. */
typedef int (*sm_authorize)(void *user, const char *request);

/* Starts a server from a JSON configuration (README.md lists the fields).
 * authorize may be NULL only with "allow_all": true.
 * Returns a handle above 0, or 0 after an error. */
int64_t sm_open(const char *config, sm_authorize authorize, void *user);

/* Adds or replaces a channel: {"number":101,"name":"...","group":"...",
 * "logo":"https://...","source":"http://.../index.m3u8"}. */
int sm_channel(int64_t server, const char *channel);
int sm_remove(int64_t server, int number);

/* Publishes one MPEG-TS segment that starts with a keyframe, at most 8 MiB.
 * The data is copied. Not needed for channels with a source. */
int sm_push(int64_t server, int number, const void *data, size_t size, int duration_ms);

/* Statistics of all channels as JSON. Free the result with sm_free. */
char *sm_stats(int64_t server);

/* Stops the server. No callback runs after it returned. Do not call it from
 * the callback. */
int sm_close(int64_t server);

/* Text of the last error in this process, "" without one. Free with sm_free. */
char *sm_error(void);
void sm_free(char *text);

/* Version, for example "1.0.0". Do not free. */
const char *sm_version(void);

#ifdef __cplusplus
}
#endif
#endif
