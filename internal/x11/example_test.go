package x11_test

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/oneplatform/internal/x11"
)

func ExampleParseDisplay() {
	d, err := x11.ParseDisplay("localhost:10.1")
	fmt.Println(d.Host, d.Number, d.Screen, d.IsLocal(), err)
	d, _ = x11.ParseDisplay(":0")
	fmt.Println(d.IsLocal())
	// Output:
	// localhost 10 1 false <nil>
	// true
}

func ExampleParseXauthority() {
	file := x11.AppendXauthority(nil, x11.AuthEntry{
		Family: x11.FamilyLocal, Address: []byte("myhost"), Number: "0",
		Name: "MIT-MAGIC-COOKIE-1", Data: []byte("0123456789abcdef"),
	})
	entries, err := x11.ParseXauthority(bytes.NewReader(file))
	fmt.Println(len(entries), entries[0].Name, string(entries[0].Address), err)
	// Output: 1 MIT-MAGIC-COOKIE-1 myhost <nil>
}

func ExampleXIMask() {
	m := x11.XIMask(x11.XIMotion, x11.XIButtonPress, x11.XIRawMotion)
	fmt.Printf("%#x\n", m)
	// Output: 0x20050
}

// A window that reports its exposure, mapped and titled.
func ExampleDial() {
	ctx := context.Background()
	c, err := x11.Dial(ctx, "") // $DISPLAY, cookie from $XAUTHORITY
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	root := c.Setup().Screens[0].Root
	win, _ := c.NewWindowID()
	c.CreateWindow(win, x11.CreateWindowParams{
		Parent: root, Width: 320, Height: 200,
		Attrs: x11.WindowAttributes{Mask: x11.CWEventMask, EventMask: x11.MaskExposure | x11.MaskStructureNotify},
	})
	title, _ := c.InternAtom(ctx, "_NET_WM_NAME", false)
	utf8, _ := c.InternAtom(ctx, "UTF8_STRING", false)
	c.SetPropertyString(win, title, utf8, "Hello")
	c.MapWindow(win)

	for {
		ev, err := c.Next(ctx)
		if err != nil {
			log.Fatal(err)
		}
		switch ev := ev.(type) {
		case *x11.ExposeEvent:
			fmt.Println("redraw", ev.Width, ev.Height)
		case *x11.Error:
			fmt.Println("request failed:", ev)
		}
	}
}

// Sharing pixels with the server through a file descriptor.
func ExampleSHM_AttachFd() {
	ctx := context.Background()
	c, err := x11.Dial(ctx, "")
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	shm, err := x11.InitSHM(ctx, c)
	if err != nil || !shm.SupportsFD() {
		log.Fatal("no shared memory with descriptors")
	}
	// f is an unlinked file in /dev/shm sized for the image, mapped with
	// syscall.Mmap by the caller.
	var f *os.File
	seg := x11.SHMSeg(1)
	shm.AttachFd(seg, f, false)
	shm.PutImage(x11.SHMPutImageParams{ /* drawable, gc, sizes, Seg: seg */ })
}

func ExampleInitRandR() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	rr, err := x11.InitRandR(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	root := c.Setup().Screens[0].Root
	res, _ := rr.GetScreenResources(ctx, root, true)
	for _, o := range res.Outputs {
		info, _ := rr.GetOutputInfo(ctx, o, res.ConfigTimestamp)
		fmt.Println(info.Name, info.WidthMM, "x", info.HeightMM, "mm")
	}
}

func ExampleInitXInput2() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	xi, err := x11.InitXInput2(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	root := c.Setup().Screens[0].Root
	xi.SelectEvents(root, x11.XIEventMask{Device: x11.XIAllMasterDevices, Mask: x11.XIMask(x11.XIMotion, x11.XIButtonPress)})
	ev, _ := c.Next(ctx)
	if m, ok := ev.(*x11.XIDeviceEvent); ok {
		fmt.Println(m.EventX, m.EventY)
	}
}

func ExampleInitXKB() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	xk, err := x11.InitXKB(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	m, _ := xk.GetMap(ctx, x11.XKBGetMapParams{Device: x11.XKBUseCoreKbd, Full: x11.XKBAllClientInfo})
	fmt.Println(len(m.Raw), "bytes of keyboard map for a keymap reader")
}

func ExampleInitPresent() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	pr, err := x11.InitPresent(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	eid, _ := c.NewID()
	var win x11.Window
	pr.SelectInput(eid, win, x11.PresentCompleteNotifyMask|x11.PresentIdleNotifyMask)
}

// Handing a GPU buffer to the server as a pixmap, for Present.
func ExampleDRI3_PixmapFromBuffers() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	dri, err := x11.InitDRI3(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	var win x11.Window
	var dmabuf *os.File
	pm, _ := c.NewPixmapID()
	dri.PixmapFromBuffers(pm, win, 640, 480, []x11.Plane{{FD: dmabuf, Stride: 640 * 4}}, 24, 32, 0 /* DRM_FORMAT_MOD_LINEAR */)
}

func ExampleInitXFixes() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	xf, err := x11.InitXFixes(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	root := c.Setup().Screens[0].Root
	clipboard, _ := c.InternAtom(ctx, "CLIPBOARD", false)
	xf.SelectSelectionInput(root, clipboard, x11.XFixesSetSelectionOwnerNotifyMask)
}

// Anything the typed layer does not wrap goes through Call.
func ExampleConn_Call() {
	ctx := context.Background()
	c, _ := x11.Dial(ctx, "")
	defer c.Close()
	// GetInputFocus has no body; the reply's bytes 8..11 are the focus window.
	r, err := c.Call(ctx, 43, 0, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(r.Data))
}
