//go:build darwin && cgo

package harness

/*
#include <stdlib.h>
#include "status_watch_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

type vnodeIdentity struct {
	device uint64
	inode  uint64
}

type watchedVnode struct {
	source *C.harness_status_vnode
	id     uintptr
}

func (v watchedVnode) close() {
	statusCallbacks.Delete(v.id)
	C.harness_status_vnode_stop(v.source)
}

// SetVnodePaths retains native watches by inode, because a dependency and
// its enclosing directory can both be replaced without changing their names.
// Their events use the same coalesced wakeup as FSEvents.
func (w *darwinStatusWatcher) SetVnodePaths(files, directories []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("harness status watcher is closed")
	}

	next := make(map[vnodeIdentity]watchedVnode)
	var problems []error
	follow := func(path string, directory bool) {
		if !filepath.IsAbs(path) {
			return
		}
		dir, parentInfo, err := vnodeParent(path)
		if err != nil {
			problems = append(problems, err)
			return
		}
		// Watch a parent even if the dependency is missing. Its native write
		// event follows creates, removes and atomic replacements.
		if err := w.followVnode(next, dir, parentInfo); err != nil {
			problems = append(problems, err)
		}
		info, err := os.Stat(path)
		if err == nil && (directory && info.IsDir() || !directory && info.Mode().IsRegular()) {
			if err := w.followVnode(next, path, info); err != nil {
				problems = append(problems, err)
			}
		} else if err != nil && !missingVnodePath(err) {
			problems = append(problems, err)
		}
	}
	for _, dir := range directories {
		follow(dir, true)
	}
	for _, file := range files {
		follow(file, false)
	}

	changed := len(next) != len(w.vnodes)
	for key, previous := range w.vnodes {
		if _, kept := next[key]; !kept {
			changed = true
			previous.close()
		}
	}
	w.vnodes = next
	if changed {
		// Reconcile once more after a missing ancestor gains a watch. A
		// descendant may have appeared between its lookup and registration.
		w.signal(false)
	}
	return errors.Join(problems...)
}

func vnodeParent(file string) (string, os.FileInfo, error) {
	for path := filepath.Dir(file); ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err == nil && info.IsDir() {
			return path, info, nil
		}
		if err != nil && !missingVnodePath(err) {
			return "", nil, err
		}
		if filepath.Dir(path) == path {
			return "", nil, fmt.Errorf("no existing directory above %q", file)
		}
	}
}

func missingVnodePath(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (w *darwinStatusWatcher) followVnode(next map[vnodeIdentity]watchedVnode, path string, info os.FileInfo) error {
	stat := info.Sys().(*syscall.Stat_t)
	key := vnodeIdentity{device: uint64(stat.Dev), inode: stat.Ino}
	if _, found := next[key]; found {
		return nil
	}
	if current, found := w.vnodes[key]; found {
		next[key] = current
		return nil
	}

	id := registerStatusCallback(func() { w.signal(false) })
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	var source *C.harness_status_vnode
	var device, inode C.uint64_t
	var directory C.Boolean
	if info.IsDir() {
		directory = 1
	}
	status := C.harness_status_vnode_start(name, directory, C.uintptr_t(id), &source, &device, &inode)
	if status != 0 {
		statusCallbacks.Delete(id)
		err := syscall.Errno(status)
		if missingVnodePath(err) {
			// The parent may have disappeared while being opened. A fresh
			// lookup will select the closest remaining ancestor.
			w.signal(false)
			return nil
		}
		return fmt.Errorf("watch %q: %w", path, err)
	}

	// Bind the identity from fstat of the descriptor, not the path lookup
	// above, which may already be stale after an atomic rename.
	opened := vnodeIdentity{device: uint64(device), inode: uint64(inode)}
	vnode := watchedVnode{source: source, id: id}
	if _, found := next[opened]; found {
		vnode.close()
	} else if current, found := w.vnodes[opened]; found {
		next[opened] = current
		vnode.close()
	} else {
		next[opened] = vnode
	}
	return nil
}
