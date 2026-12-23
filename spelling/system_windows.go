package spelling

import (
	"fmt"
	"runtime"
	"sync"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const noDictionaryHint = " (add the language in Settings, Time and language)"

// system is the Spell Checking API.
type system struct{}

func systemProviders() []provider { return []provider{system{}, installed()} }

func userLanguage() string { return w32.UserLocale() }

// com is the one thread that makes every call to the Spell Checking API. It
// joins the multithreaded apartment and never leaves: when the last thread of
// the apartment calls CoUninitialize, the DLLs COM loaded are unloaded and the
// thread's resources freed
// (https://learn.microsoft.com/windows/win32/api/combaseapi/nf-combaseapi-couninitialize),
// and opening a checker right after that fails now and then.
var com struct {
	sync.Mutex
	calls chan func()
	// factory is used on the thread only; the zero value is none yet.
	factory w32.SpellFactory
}

// onCOM runs fn on the COM thread, starting it at the first call.
func onCOM(fn func()) error {
	com.Lock()
	if com.calls == nil {
		calls, ready := make(chan func()), make(chan error)
		go func() {
			runtime.LockOSThread()
			if h := w32.CoInitialize(true); h.Failed() {
				runtime.UnlockOSThread()
				ready <- h
				return
			}
			ready <- nil
			for f := range calls {
				f()
			}
		}()
		if err := <-ready; err != nil {
			com.Unlock()
			return err
		}
		com.calls = calls
	}
	calls := com.calls
	com.Unlock()
	done := make(chan struct{})
	calls <- func() { defer close(done); fn() }
	<-done
	return nil
}

// withFactory runs fn on the COM thread with the factory. A factory that
// failed is dropped, so that the next try makes a new one.
func withFactory(fn func(w32.SpellFactory) error) (err error) {
	if e := onCOM(func() {
		if !com.factory.Valid() {
			if com.factory, err = w32.NewSpellFactory(); err != nil {
				return
			}
		}
		if err = fn(com.factory); err != nil {
			com.factory.Release()
			com.factory = w32.SpellFactory{}
		}
	}); e != nil {
		return e
	}
	return err
}

func (system) languages() (out []string, err error) {
	err = withFactory(func(f w32.SpellFactory) (err error) { out, err = f.Languages(); return err })
	if err != nil {
		return nil, transientError{fmt.Errorf("cannot list the spell checkers of Windows: %w", err)}
	}
	return out, nil
}

// systemChecker is one checker object, used on the COM thread.
type systemChecker struct{ c w32.SpellChecker }

func (system) open(tag string) (engine, error) {
	var c w32.SpellChecker
	err := withFactory(func(f w32.SpellFactory) (err error) { c, err = f.NewSpellChecker(tag); return err })
	if err != nil {
		// The tag was listed, so even "not supported" may pass.
		return nil, transientError{fmt.Errorf("cannot open the Windows checker for %s: %w", tag, err)}
	}
	return systemChecker{c}, nil
}

func (e systemChecker) do(fn func(w32.SpellChecker)) error {
	return onCOM(func() { fn(e.c) })
}

// check asks Windows word by word.
func (e systemChecker) check(text string) (out []Range, err error) {
	if e := e.do(func(c w32.SpellChecker) {
		for r := range words(text) {
			var ok bool
			if ok, err = c.Correct(text[r.Start:r.End]); err != nil {
				return
			}
			if !ok {
				out = append(out, r)
			}
		}
	}); e != nil {
		return nil, e
	}
	return out, err
}

func (e systemChecker) suggest(word string, max int) (out []string, err error) {
	if e := e.do(func(c w32.SpellChecker) { out, err = c.Suggest(word, max) }); e != nil {
		return nil, e
	}
	return out, err
}

func (e systemChecker) close() { _ = e.do(w32.SpellChecker.Release) }
