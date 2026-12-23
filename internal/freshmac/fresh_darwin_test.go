//go:build darwin && !ios && (amd64 || arm64)

package freshmac

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/audio"
	"recursiveai.org/go/oneplatform/capture"
	"recursiveai.org/go/oneplatform/macos"
	"recursiveai.org/go/oneplatform/media"
	"recursiveai.org/go/oneplatform/presence"
	"recursiveai.org/go/oneplatform/region"
	"recursiveai.org/go/oneplatform/secret"
	"recursiveai.org/go/oneplatform/speech"
	"recursiveai.org/go/oneplatform/spelling"
	"recursiveai.org/go/oneplatform/sysinput"
)

const entryVar = "ONEPLATFORM_FRESH_ENTRY"

// Each entry is one public way into the system. Each runs as the first of its process. None opens a window, makes a
// sound, posts input, reads the pasteboard or a keychain, or raises a prompt.
// An error is a fine answer: only the process ending badly is a failure.
var entries = map[string]func(context.Context) (any, error){
	"spelling.UserLanguage": func(context.Context) (any, error) { return spelling.UserLanguage(), nil },
	"spelling.Languages":    func(context.Context) (any, error) { return spelling.Languages(), nil },
	"spelling.Check": func(context.Context) (any, error) {
		c, err := spelling.New()
		if err != nil {
			return nil, err
		}
		defer c.Close()
		if _, err := c.Check("helo world"); err != nil {
			return nil, err
		}
		return c.Suggest("helo", 3)
	},
	"speech.Voices": func(ctx context.Context) (any, error) {
		s := speech.New(nil)
		defer s.Close()
		v, err := s.Voices(ctx)
		return len(v), err
	},
	"audio.Open": func(context.Context) (any, error) {
		s, err := audio.Open(audio.Format{Rate: 48000, Channels: 2})
		if err != nil {
			return nil, err
		}
		return "opened", s.Close()
	},
	"media.CanPlayType": func(context.Context) (any, error) {
		return media.CanPlayType(`video/mp4; codecs="hvc1.1.6.L93.B0"`), nil
	},
	"presence.Can": func(ctx context.Context) (any, error) { return presence.Can(ctx, presence.Options{}) },
	"secret.OpenVault": func(ctx context.Context) (any, error) {
		v, err := secret.OpenVault(ctx)
		if err != nil {
			return nil, err
		}
		return "opened", v.Close()
	},
	"sysinput.Open": func(ctx context.Context) (any, error) {
		s, err := sysinput.Open(ctx)
		if err != nil {
			return nil, err
		}
		return "opened", s.Close()
	},
	"region.Current":   func(context.Context) (any, error) { return region.Current(), nil },
	"capture.Displays": func(ctx context.Context) (any, error) { return capture.Displays(ctx) },
	"macos.Getenv": func(context.Context) (any, error) {
		v, _ := macos.Getenv("HOME")
		return v != "", nil
	},
	// The frameworks first loaded away from the first thread, then AppKit on it.
	"load off the first thread, then an app": func(context.Context) (any, error) {
		tag := make(chan string)
		go func() { tag <- spelling.UserLanguage() }()
		language := <-tag
		a, err := oneplatform.New()
		if err != nil {
			return language, err
		}
		return language, a.Close()
	},
	"macos.Setenv": func(context.Context) (any, error) { return nil, macos.Setenv(entryVar+"_SET", "1") },
}

// The child of TestFirstCall runs its one entry on the main goroutine, which
// package initialisation leaves on the first thread.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	name := os.Getenv(entryVar)
	if name == "" {
		os.Exit(m.Run())
	}
	entry := entries[name]
	if entry == nil {
		fmt.Println("no such entry")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	v, err := entry(ctx)
	fmt.Printf("%s: %v, %v\n", name, v, err)
	os.Exit(0)
}

func TestFirstCall(t *testing.T) {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0])
			cmd.Env = append(os.Environ(), entryVar+"="+name)
			out, err := cmd.CombinedOutput()
			text := string(out)
			if len(text) > 8<<10 {
				text = text[:8<<10]
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, text)
			}
			t.Log(strings.TrimSpace(text))
		})
	}
}
