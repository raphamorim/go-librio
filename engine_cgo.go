//go:build cgo && !librio_wasm && ((darwin && arm64) || librio_cgo)

package librio

/*
#cgo darwin,arm64 LDFLAGS: ${SRCDIR}/librio_darwin_arm64.a -lc++
#cgo darwin,amd64 LDFLAGS: ${SRCDIR}/librio_darwin_amd64.a -lc++
#cgo linux,arm64,!musl LDFLAGS: ${SRCDIR}/librio_linux_arm64.a -lstdc++ -lm -ldl -lpthread
#cgo linux,arm64,musl LDFLAGS: ${SRCDIR}/librio_linux_arm64_musl.a -lstdc++
#cgo linux,amd64,!musl LDFLAGS: ${SRCDIR}/librio_linux_amd64.a -lstdc++ -lm -ldl -lpthread
#cgo linux,amd64,musl LDFLAGS: ${SRCDIR}/librio_linux_amd64_musl.a -lstdc++
#cgo noescape rio_call
#cgo nocallback rio_call
#include "librio_go.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// Engine is how this build runs librio: "cgo" or "wasm".
const Engine = "cgo"

// Runtime is what terminals are made from. In the cgo engine librio is linked
// in, so it holds nothing.
type Runtime struct{}

// NewRuntime returns a runtime.
func NewRuntime(...RuntimeOption) (*Runtime, error) { return &Runtime{}, nil }

// Close does nothing. Terminals must be closed themselves.
func (r *Runtime) Close() error { return nil }

// engine is a native terminal.
type engine struct {
	handle *C.rio_handle
	reply  C.rio_reply
}

func (r *Runtime) newEngine() (engine, error) {
	return engine{handle: C.rio_handle_new()}, nil
}

func (e *engine) call(op op, input []byte, args []uint64) (uint64, error) {
	var in [8]C.uint64_t
	for i, arg := range args {
		in[i] = C.uint64_t(arg)
	}
	var reply C.rio_reply
	C.rio_call(e.handle, C.uint32_t(op), &in[0],
		(*C.uint8_t)(unsafe.SliceData(input)), C.size_t(len(input)), &reply)
	e.reply = reply
	if reply.panicked != 0 {
		message, _ := e.result(1)
		return 0, errors.New(string(message))
	}
	return uint64(reply.value), nil
}

// result returns the bytes of the last call.
func (e *engine) result(uint64) ([]byte, bool) {
	return unsafe.Slice((*byte)(unsafe.Pointer(e.reply.data)), int(e.reply.len)), true
}

func (e *engine) close() error {
	C.rio_handle_free(e.handle)
	e.handle = nil
	return nil
}
