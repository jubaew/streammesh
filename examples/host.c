/* Loads the plugin at run time and serves one configuration.
 *
 *   cc -I plugin examples/host.c -o host        (add -ldl on old systems)
 *   ./host ./build/libstreammesh.so config.json
 */
#include <dlfcn.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

#include "streammesh.h"

static volatile sig_atomic_t stop;
static void on_signal(int n) { (void)n; stop = 1; }

/* Ask your own user system here. This example lets everybody in. */
static int authorize(void *user, const char *request) {
	(void)user;
	printf("authorize %s\n", request);
	fflush(stdout);
	return SM_ALLOW;
}

static char *read_file(const char *path) {
	FILE *f = fopen(path, "rb");
	if (!f) return NULL;
	fseek(f, 0, SEEK_END);
	long n = ftell(f);
	rewind(f);
	char *text = n < 0 ? NULL : malloc((size_t)n + 1);
	if (text) text[fread(text, 1, (size_t)n, f)] = 0;
	fclose(f);
	return text;
}

int main(int argc, char **argv) {
	if (argc != 3) {
		fprintf(stderr, "usage: %s libstreammesh.so config.json\n", argv[0]);
		return 2;
	}
	void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
	if (!lib) {
		fprintf(stderr, "%s\n", dlerror());
		return 1;
	}
	int64_t (*open_server)(const char *, sm_authorize, void *) =
		(int64_t (*)(const char *, sm_authorize, void *))dlsym(lib, "sm_open");
	char *(*stats)(int64_t) = (char *(*)(int64_t))dlsym(lib, "sm_stats");
	int (*close_server)(int64_t) = (int (*)(int64_t))dlsym(lib, "sm_close");
	char *(*last_error)(void) = (char *(*)(void))dlsym(lib, "sm_error");
	void (*free_text)(char *) = (void (*)(char *))dlsym(lib, "sm_free");
	if (!open_server || !stats || !close_server || !last_error || !free_text) {
		fprintf(stderr, "not a StreamMesh plugin\n");
		return 1;
	}
	char *config = read_file(argv[2]);
	if (!config) {
		perror(argv[2]);
		return 1;
	}
	int64_t server = open_server(config, authorize, NULL);
	free(config);
	if (!server) {
		char *text = last_error();
		fprintf(stderr, "%s\n", text);
		free_text(text);
		return 1;
	}
	signal(SIGINT, on_signal);
	signal(SIGTERM, on_signal);
	while (!stop) {
		sleep(5);
		char *text = stats(server);
		if (text) {
			printf("%s\n", text);
			fflush(stdout);
			free_text(text);
		}
	}
	return close_server(server) == SM_OK ? 0 : 1; /* do not dlclose a Go library */
}
