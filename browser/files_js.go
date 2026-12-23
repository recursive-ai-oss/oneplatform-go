//go:build js && wasm

package browser

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"context"
	"sort"
	"strings"
	"sync"
	"syscall/js"
)

// FileArea is a keyed byte store that survives page reloads. Reads and
// writes are synchronous and served from memory; writes reach IndexedDB in the
// background, and [FileArea.Status] reports how that is going. Until [FileArea.Open]
// succeeds the area lives in memory only and its kind is "memory". It is safe
// for concurrent use.
type FileArea struct {
	mu      sync.Mutex
	files   map[string][]byte
	total   int
	db      js.Value
	kind    string
	pending int
	failed  int
	why     string
}

// Files is the page's file area.
func Files() *FileArea { return files }

var files = &FileArea{kind: "memory", files: map[string][]byte{}}

// FileStatus says how the area is persisting.
type FileStatus struct {
	// Kind is "indexeddb" once opened, "memory" before.
	Kind string
	// Pending is the number of writes and deletes not yet committed.
	Pending int
	// Failed counts writes and deletes the browser refused, for instance when
	// the origin's storage quota is spent; their data stays in memory until
	// the page closes.
	Failed int
	// Why is the browser's name for the latest failure ("QuotaExceededError"),
	// empty when none failed.
	Why string
}

const (
	dbName    = "oneplatform"
	storeName = "files"
)

// ErrStorageUnavailable means IndexedDB cannot be opened (private browsing
// modes, a sandboxed frame).
var ErrStorageUnavailable = errs.Unsupported("browser: indexedDB is not available")

// Open loads the stored files into memory from IndexedDB, creating the
// database on first use. Call it before the program starts reading; it waits
// for the browser, so call it from a goroutine other than a JavaScript
// callback.
func (a *FileArea) Open(ctx context.Context) error {
	idb := js.Global().Get("indexedDB")
	if !idb.Truthy() {
		return ErrStorageUnavailable
	}
	type result struct {
		db  js.Value
		err error
	}
	done := make(chan result, 1)
	var fs []js.Func
	release := func() {
		for _, f := range fs {
			f.Release()
		}
	}
	fn := func(f func(args []js.Value)) js.Func {
		jf := js.FuncOf(func(_ js.Value, args []js.Value) any { f(args); return nil })
		fs = append(fs, jf)
		return jf
	}
	req := idb.Call("open", dbName, 1)
	req.Set("onupgradeneeded", fn(func(args []js.Value) {
		db := req.Get("result")
		if !db.Get("objectStoreNames").Call("contains", storeName).Bool() {
			db.Call("createObjectStore", storeName)
		}
	}))
	req.Set("onerror", fn(func(args []js.Value) {
		if len(args) > 0 {
			args[0].Call("preventDefault")
		}
		done <- result{err: ErrStorageUnavailable}
	}))
	req.Set("onsuccess", fn(func(args []js.Value) { done <- result{db: req.Get("result")} }))
	var r result
	select {
	case r = <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	if r.err != nil {
		release()
		return r.err
	}
	// Read everything with one cursor.
	loaded := make(chan error, 1)
	m := map[string][]byte{}
	total := 0
	tx := r.db.Call("transaction", storeName, "readonly")
	cur := tx.Call("objectStore", storeName).Call("openCursor")
	cur.Set("onsuccess", fn(func([]js.Value) {
		c := cur.Get("result")
		if c.IsNull() {
			loaded <- nil
			return
		}
		v := c.Get("value")
		b := make([]byte, v.Get("byteLength").Int())
		js.CopyBytesToGo(b, js.Global().Get("Uint8Array").New(v.Get("buffer"), v.Get("byteOffset"), v.Get("byteLength")))
		m[c.Get("key").String()] = b
		total += len(b)
		c.Call("continue")
	}))
	cur.Set("onerror", fn(func(args []js.Value) {
		if len(args) > 0 {
			args[0].Call("preventDefault")
		}
		loaded <- ErrStorageUnavailable
	}))
	select {
	case err := <-loaded:
		release()
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	a.mu.Lock()
	for k, v := range a.files { // writes made before Open win
		if old, ok := m[k]; ok {
			total -= len(old)
		}
		m[k] = v
		total += len(v)
	}
	a.files, a.total, a.db, a.kind = m, total, r.db, "indexeddb"
	a.mu.Unlock()
	return nil
}

func checkKey(key string) error {
	if key == "" || len(key) > MaxKeyBytes {
		return ErrBadKey
	}
	return nil
}

// Write stores data under key, replacing any earlier file; a nil or empty
// slice makes an empty file. It returns ErrBadKey or ErrTooLarge without
// changing anything. The data is copied.
func (a *FileArea) Write(key string, data []byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return ErrTooLarge
	}
	a.mu.Lock()
	if a.total-len(a.files[key])+len(data) > MaxAreaBytes {
		a.mu.Unlock()
		return ErrTooLarge
	}
	cp := append([]byte{}, data...)
	a.total += len(cp) - len(a.files[key])
	a.files[key] = cp
	db := a.db
	if db.Truthy() {
		a.pending++
	}
	a.mu.Unlock()
	if db.Truthy() {
		arr := js.Global().Get("Uint8Array").New(len(cp))
		js.CopyBytesToJS(arr, cp)
		a.commit(db, func(store js.Value) { store.Call("put", arr, key) })
	}
	return nil
}

// Delete removes the file under key; a missing key is not an error.
func (a *FileArea) Delete(key string) {
	a.mu.Lock()
	old, had := a.files[key]
	delete(a.files, key)
	a.total -= len(old)
	db := a.db
	if had && db.Truthy() {
		a.pending++
	}
	a.mu.Unlock()
	if had && db.Truthy() {
		a.commit(db, func(store js.Value) { store.Call("delete", key) })
	}
}

// commit runs op in a read-write transaction and settles the pending count
// when the transaction completes or aborts.
func (a *FileArea) commit(db js.Value, op func(store js.Value)) {
	var tx js.Value
	settle := func(err string) {
		a.mu.Lock()
		a.pending--
		if err != "" {
			a.failed++
			a.why = err
		}
		a.mu.Unlock()
	}
	var complete, abort js.Func
	release := func() { complete.Release(); abort.Release() }
	complete = js.FuncOf(func(js.Value, []js.Value) any { settle(""); release(); return nil })
	abort = js.FuncOf(func(js.Value, []js.Value) any {
		name := "AbortError"
		if e := tx.Get("error"); e.Truthy() {
			name = e.Get("name").String()
		}
		settle(name)
		release()
		return nil
	})
	defer func() {
		// The browser can throw at once (a closed database).
		if r := recover(); r != nil {
			settle("InvalidStateError")
			release()
		}
	}()
	tx = db.Call("transaction", storeName, "readwrite")
	tx.Set("oncomplete", complete)
	tx.Set("onabort", abort)
	op(tx.Call("objectStore", storeName))
}

// Read returns a copy of the file under key and whether it exists.
func (a *FileArea) Read(key string) ([]byte, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, ok := a.files[key]
	if !ok {
		return nil, false
	}
	return append([]byte{}, b...), true
}

// Size returns the file's length in bytes, or -1 when it does not exist.
func (a *FileArea) Size(key string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if b, ok := a.files[key]; ok {
		return len(b)
	}
	return -1
}

// List returns the keys that start with prefix, in byte order.
func (a *FileArea) List(prefix string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for k := range a.files {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Status reports how persistence is going.
func (a *FileArea) Status() FileStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return FileStatus{Kind: a.kind, Pending: a.pending, Failed: a.failed, Why: a.why}
}
