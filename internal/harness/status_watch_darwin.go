//go:build darwin && cgo

package harness

/*
#cgo LDFLAGS: -framework CoreFoundation -framework CoreServices -framework Security
#include <stdlib.h>
#include "status_watch_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

type darwinStatusWatcher struct {
	mu       sync.Mutex // serializes native stream replacement and shutdown
	paths    []string
	stream   C.FSEventStreamRef
	streamID uintptr
	keychain *keychainStatusSubscription
	vnodes   map[vnodeIdentity]watchedVnode

	signalMu sync.Mutex // native callbacks never need mu
	changes  chan struct{}
	dirty    bool
	closed   bool
}

var errStatusFSEventsUnavailable = errors.New("FSEventStreamStart returned false for harness status watcher")

func newStatusChangeWatcher() (statusChangeWatcher, error) {
	watcher := &darwinStatusWatcher{changes: make(chan struct{}, 1)}
	subscription, err := subscribeKeychainStatus(watcher)
	watcher.keychain = subscription
	return watcher, err
}

func (w *darwinStatusWatcher) SetPaths(directories []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("harness status watcher is closed")
	}
	if slices.Equal(w.paths, directories) {
		return nil
	}

	var stream C.FSEventStreamRef
	var id uintptr
	if len(directories) > 0 {
		paths, err := newFSEventPaths(directories)
		if err != nil {
			return err
		}
		defer C.CFRelease(C.CFTypeRef(paths))
		id = registerStatusCallback(func() { w.signal(false) })
		stream = C.harness_status_create_stream(paths, C.uintptr_t(id))
		if stream == nil {
			statusCallbacks.Delete(id)
			return errors.New("create harness FSEvents stream")
		}
		if C.FSEventStreamStart(stream) == 0 {
			statusCallbacks.Delete(id)
			C.FSEventStreamInvalidate(stream)
			C.FSEventStreamRelease(stream)
			return errStatusFSEventsUnavailable
		}
	}

	// Start the replacement before retiring the old stream. If startup
	// fails, the previous subscription remains active.
	w.stopStream()
	w.paths = slices.Clone(directories)
	w.stream, w.streamID = stream, id
	return nil
}

func newFSEventPaths(directories []string) (C.CFArrayRef, error) {
	paths := C.harness_status_paths()
	if paths == 0 {
		return 0, errors.New("allocate harness FSEvents paths")
	}
	for _, directory := range directories {
		if strings.ContainsRune(directory, 0) {
			C.CFRelease(C.CFTypeRef(paths))
			return 0, errors.New("harness FSEvents path contains NUL")
		}
		path := C.CString(directory)
		added := C.harness_status_append_path(paths, path)
		C.free(unsafe.Pointer(path))
		if added == 0 {
			C.CFRelease(C.CFTypeRef(paths))
			return 0, errors.New("encode harness FSEvents path")
		}
	}
	return C.CFArrayRef(paths), nil
}

// Compare with the paths on the actual native stream, rather than the Go copy.
func (w *darwinStatusWatcher) fseventPathsMatch(directories []string) bool {
	if w.stream == nil {
		return len(directories) == 0
	}
	actual := C.FSEventStreamCopyPathsBeingWatched(w.stream)
	if actual == 0 {
		return false
	}
	defer C.CFRelease(C.CFTypeRef(actual))
	expected, err := newFSEventPaths(directories)
	if err != nil {
		return false
	}
	defer C.CFRelease(C.CFTypeRef(expected))
	return C.CFEqual(C.CFTypeRef(actual), C.CFTypeRef(expected)) != 0
}

func (w *darwinStatusWatcher) stopStream() {
	if w.stream != nil {
		statusCallbacks.Delete(w.streamID)
		C.FSEventStreamStop(w.stream)
		C.FSEventStreamInvalidate(w.stream)
		C.FSEventStreamRelease(w.stream)
		w.stream, w.streamID = nil, 0
	}
}

func (w *darwinStatusWatcher) Changes() <-chan struct{} { return w.changes }

func (w *darwinStatusWatcher) TakeKeychainChange() bool {
	w.signalMu.Lock()
	defer w.signalMu.Unlock()
	dirty := w.dirty
	w.dirty = false
	return dirty
}

func (w *darwinStatusWatcher) signal(keychain bool) {
	w.signalMu.Lock()
	defer w.signalMu.Unlock()
	if w.closed {
		return
	}
	w.dirty = w.dirty || keychain
	select {
	case w.changes <- struct{}{}:
	default:
	}
}

func (w *darwinStatusWatcher) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.signalMu.Lock()
	w.closed = true
	close(w.changes)
	w.signalMu.Unlock()

	w.stopStream()
	for _, vnode := range w.vnodes {
		vnode.close()
	}
	w.vnodes = nil
	if w.keychain != nil {
		w.keychain.unsubscribe(w)
		w.keychain = nil
	}
}

var (
	nextStatusCallbackID atomic.Uint64
	statusCallbacks      sync.Map // uintptr -> func()
)

func registerStatusCallback(callback func()) uintptr {
	id := uintptr(nextStatusCallbackID.Add(1))
	statusCallbacks.Store(id, callback)
	return id
}

// Only a numeric ID crosses the C boundary. A late callback either acquires a
// live Go reference here or finds that its subscription has already been removed.
//
//export harnessStatusChanged
func harnessStatusChanged(id C.uintptr_t) {
	if callback, ok := statusCallbacks.Load(uintptr(id)); ok {
		callback.(func())()
	}
}

// Security.framework unregisters by callback function. Share one registration
// for all watchers and retire it after the last watcher unsubscribes.
var keychainStatus struct {
	sync.Mutex
	active *keychainStatusSubscription
}

type keychainStatusSubscription struct {
	watchers sync.Map // *darwinStatusWatcher -> struct{}
	count    int      // protected by keychainStatus.Mutex
	stop     func()
}

func subscribeKeychainStatus(watcher *darwinStatusWatcher) (*keychainStatusSubscription, error) {
	keychainStatus.Lock()
	defer keychainStatus.Unlock()
	subscription := keychainStatus.active
	if subscription == nil {
		subscription = &keychainStatusSubscription{}
		subscription.watchers.Store(watcher, struct{}{})
		stop, err := startKeychainStatus(subscription.signal)
		if err != nil {
			return nil, err
		}
		subscription.stop = stop
		keychainStatus.active = subscription
	} else {
		subscription.watchers.Store(watcher, struct{}{})
	}
	subscription.count++
	return subscription, nil
}

func (s *keychainStatusSubscription) signal() {
	s.watchers.Range(func(watcher, _ any) bool {
		watcher.(*darwinStatusWatcher).signal(true)
		return true
	})
}

func (s *keychainStatusSubscription) unsubscribe(watcher *darwinStatusWatcher) {
	keychainStatus.Lock()
	defer keychainStatus.Unlock()
	s.watchers.Delete(watcher)
	s.count--
	if s.count == 0 {
		s.stop()
		keychainStatus.active = nil
	}
}

func startKeychainStatus(callback func()) (func(), error) {
	id := registerStatusCallback(callback)
	type registration struct {
		loop   C.CFRunLoopRef
		source C.CFRunLoopSourceRef
		status C.OSStatus
	}
	ready := make(chan registration, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		loop := C.CFRunLoopGetCurrent()
		var source C.CFRunLoopSourceRef
		status := C.harness_status_keychain_start(loop, C.uintptr_t(id), &source)
		ready <- registration{loop, source, status}
		if status == 0 {
			C.harness_status_keychain_run(source)
		}
	}()
	result := <-ready
	if result.status != 0 {
		statusCallbacks.Delete(id)
		<-done
		return nil, fmt.Errorf("register harness Keychain callback (OSStatus %d)", result.status)
	}
	return func() {
		statusCallbacks.Delete(id)
		C.harness_status_keychain_stop(result.loop, result.source)
		<-done
		C.CFRelease(C.CFTypeRef(result.source))
		C.CFRelease(C.CFTypeRef(result.loop))
	}, nil
}
