#include "streammesh.h"

static inline int sm_ask(sm_authorize f, void *user, const char *request) {
	return f(user, request);
}
