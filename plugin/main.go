// Command plugin builds libstreammesh.so, the C interface of package server:
//
//	go build -buildmode=c-shared -o libstreammesh.so ./plugin
package main

/*
#include <stdlib.h>
#include "call.h"
typedef const char constchar;
typedef const void constvoid;
*/
import "C"

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unsafe"

	"github.com/jubaew/streammesh/server"
)

// instance keeps the callback from running after sm_close.
type instance struct {
	*server.Server
	calls  sync.RWMutex
	closed bool
}

var state struct {
	sync.RWMutex
	last    int64
	servers map[int64]*instance
	err     string
}
var version = C.CString(server.Version)

func main() {}

func fail(err error) C.int {
	state.Lock()
	state.err = err.Error()
	state.Unlock()
	if errors.Is(err, server.ErrChannel) {
		return C.SM_NO_CHANNEL
	}
	return C.SM_ERROR
}
func find(id C.int64_t) *instance {
	state.RLock()
	defer state.RUnlock()
	return state.servers[int64(id)]
}

//export sm_open
func sm_open(config *C.constchar, authorize C.sm_authorize, user unsafe.Pointer) C.int64_t {
	if config == nil {
		fail(errors.New("config is missing"))
		return 0
	}
	c, err := server.Parse([]byte(C.GoString(config)))
	if err != nil {
		fail(err)
		return 0
	}
	if c.Listen == "" {
		fail(errors.New("config needs listen, for example \"127.0.0.1:8090\""))
		return 0
	}
	in := &instance{}
	if authorize != nil {
		c.Authorize = func(r server.Request) server.Decision {
			in.calls.RLock()
			defer in.calls.RUnlock()
			if in.closed {
				return server.Deny
			}
			b, _ := json.Marshal(r)
			text := C.CString(string(b))
			defer C.free(unsafe.Pointer(text))
			return server.Decision(C.sm_ask(authorize, user, text))
		}
	}
	in.Server, err = server.New(c)
	if err != nil {
		fail(err)
		return 0
	}
	state.Lock()
	defer state.Unlock()
	if state.servers == nil {
		state.servers = map[int64]*instance{}
	}
	state.last++
	state.servers[state.last] = in
	return C.int64_t(state.last)
}

//export sm_channel
func sm_channel(id C.int64_t, channel *C.constchar) C.int {
	in := find(id)
	if in == nil {
		return C.SM_NO_SERVER
	}
	if channel == nil {
		return fail(errors.New("channel is missing"))
	}
	var c server.Channel
	if err := json.Unmarshal([]byte(C.GoString(channel)), &c); err != nil {
		return fail(err)
	}
	if err := in.SetChannel(c); err != nil {
		return fail(err)
	}
	return C.SM_OK
}

//export sm_remove
func sm_remove(id C.int64_t, number C.int) C.int {
	in := find(id)
	if in == nil {
		return C.SM_NO_SERVER
	}
	if err := in.RemoveChannel(int(number)); err != nil {
		return fail(err)
	}
	return C.SM_OK
}

//export sm_push
func sm_push(id C.int64_t, number C.int, data *C.constvoid, size C.size_t, durationMS C.int) C.int {
	in := find(id)
	if in == nil {
		return C.SM_NO_SERVER
	}
	if data == nil || size == 0 || size > 8<<20 {
		return fail(server.ErrSegment)
	}
	// Push copies the bytes before it returns.
	b := unsafe.Slice((*byte)(unsafe.Pointer(data)), int(size))
	if err := in.Push(int(number), b, time.Duration(durationMS)*time.Millisecond); err != nil {
		return fail(err)
	}
	return C.SM_OK
}

//export sm_stats
func sm_stats(id C.int64_t) *C.char {
	in := find(id)
	if in == nil {
		return nil
	}
	b, _ := json.Marshal(in.Stats())
	return C.CString(string(b))
}

//export sm_close
func sm_close(id C.int64_t) C.int {
	state.Lock()
	in := state.servers[int64(id)]
	delete(state.servers, int64(id))
	state.Unlock()
	if in == nil {
		return C.SM_NO_SERVER
	}
	in.Close()
	// Wait for callbacks that are still running.
	in.calls.Lock()
	in.closed = true
	in.calls.Unlock()
	return C.SM_OK
}

//export sm_error
func sm_error() *C.char {
	state.RLock()
	defer state.RUnlock()
	return C.CString(state.err)
}

//export sm_free
func sm_free(text *C.char) { C.free(unsafe.Pointer(text)) }

//export sm_version
func sm_version() *C.constchar { return (*C.constchar)(version) }
