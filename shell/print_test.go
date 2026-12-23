package shell_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/shell"
)

// printPortal answers PreparePrint and Print as the portal documents them.
func printPortal(t *testing.T, prepare, printed uint32) (addr string, asked chan map[string]dbus.Variant, got chan []byte) {
	addr = startBus(t)
	srv := dial(t, addr)
	asked, got = make(chan map[string]dbus.Variant, 4), make(chan []byte, 4)
	respond := func(m *dbus.Message, options map[string]dbus.Variant, code uint32, results map[string]dbus.Variant) ([]any, error) {
		token, _ := options["handle_token"].Value.(string)
		path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + replaceDots(m.Sender[1:]) + "/" + token)
		go srv.EmitSignal(context.Background(), path, "org.freedesktop.portal.Request", "Response", code, results)
		return []any{path}, nil
	}
	err := srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{
		Name: "org.freedesktop.portal.Print",
		Properties: []dbus.Property{{Name: "version", Signature: "u", Access: dbus.AccessRead,
			Get: func() (any, error) { return uint32(3), nil }}},
		Methods: []dbus.Method{
			{Name: "PreparePrint", In: []dbus.Arg{{Signature: "s"}, {Signature: "s"}, {Signature: "a{sv}"}, {Signature: "a{sv}"}, {Signature: "a{sv}"}},
				Out: []dbus.Arg{{Signature: "o"}}, Handler: func(m *dbus.Message) ([]any, error) {
					var parent, title string
					var settings, setup, options map[string]dbus.Variant
					if err := m.Store(&parent, &title, &settings, &setup, &options); err != nil {
						return nil, err
					}
					asked <- settings
					text := func(s string) dbus.Variant { return dbus.Variant{Sig: "s", Value: s} }
					return respond(m, options, prepare, map[string]dbus.Variant{
						"token": {Sig: "u", Value: uint32(7)},
						"settings": {Sig: "a{sv}", Value: map[string]dbus.Variant{
							"printer": text("Kit"), "n-copies": text("2"), "use-color": text("false"), "collate": text("true"),
							"orientation": text("landscape"), "print-pages": text("ranges"), "page-ranges": text("0-1")}},
						"page-setup": {Sig: "a{sv}", Value: map[string]dbus.Variant{
							"Width": {Sig: "d", Value: 210.0}, "Height": {Sig: "d", Value: 297.0}}},
					})
				}},
			{Name: "Print", In: []dbus.Arg{{Signature: "s"}, {Signature: "s"}, {Signature: "h"}, {Signature: "a{sv}"}},
				Out: []dbus.Arg{{Signature: "o"}}, Handler: func(m *dbus.Message) ([]any, error) {
					var parent, title string
					var fd dbus.UnixFD
					var options map[string]dbus.Variant
					if err := m.Store(&parent, &title, &fd, &options); err != nil || int(fd) >= len(m.Files) {
						return nil, errors.New("no file")
					}
					if options["token"].Value != uint32(7) {
						return nil, errors.New("wrong token")
					}
					file := m.Files[fd]
					if _, err := file.Write([]byte("x")); err == nil {
						return nil, errors.New("the file can be written")
					}
					data, err := io.ReadAll(file)
					if err != nil {
						return nil, err
					}
					got <- data
					return respond(m, options, printed, map[string]dbus.Variant{})
				}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)
	return addr, asked, got
}

func TestPrintPortal(t *testing.T) {
	addr, asked, got := printPortal(t, 0, 0)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	session, err := d.PrintDialog(ctx5(t), shell.PrintDialog{Title: "Job", Pages: 3,
		Settings: shell.PrintSettings{Copies: 3, Landscape: true, Pages: []shell.PageRange{{From: 1, To: 1}, {From: 3, To: 4}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	hints := <-asked
	if hints["n-copies"].Value != "3" || hints["orientation"].Value != "landscape" || hints["page-ranges"].Value != "0,2-3" {
		t.Error("hints", hints)
	}
	s := session.Settings()
	if s.PaperWidth < 595 || s.PaperWidth > 596 || s.PaperHeight < 841 || s.PaperHeight > 843 {
		t.Error("paper", s.PaperWidth, s.PaperHeight)
	}
	s.PaperWidth, s.PaperHeight = 0, 0
	want := shell.PrintSettings{Printer: "Kit", Copies: 2, Landscape: true, Monochrome: true, Collate: true,
		Pages: []shell.PageRange{{From: 1, To: 2}}}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("settings %+v", s)
	}
	r, err := session.Print(ctx5(t), shell.PrintDocument{PDF: []byte("%PDF-1.4\n"), Pages: 3})
	if err != nil || r != (shell.PrintResult{Pages: 2}) {
		t.Fatal(r, err)
	}
	if data := <-got; string(data) != "%PDF-1.4\n" {
		t.Errorf("sent %q", data)
	}
	if _, err := session.Print(ctx5(t), shell.PrintDocument{}); !errors.Is(err, shell.ErrPrintDocument) {
		t.Error("an empty document", err)
	}
	if _, err := d.PrinterSession(ctx5(t), shell.PrintSettings{}); !errors.Is(err, shell.ErrUnavailable) {
		t.Error("a session without a dialog", err)
	}
}

func TestPrintPortalCancelAndRefuse(t *testing.T) {
	for _, c := range []struct {
		prepare, printed uint32
		want             shell.PrintResult
		fail             error
	}{{1, 0, shell.PrintResult{}, shell.ErrCanceled}, {0, 1, shell.PrintResult{}, shell.ErrCanceled}, {0, 2, shell.PrintResult{}, shell.ErrPrintFailed}} {
		addr, _, _ := printPortal(t, c.prepare, c.printed)
		d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr))
		if err != nil {
			t.Fatal(err)
		}
		r, err := d.Print(ctx5(t), shell.PrintDialog{}, shell.PrintDocument{PDF: []byte("%PDF"), Pages: 1})
		if r != c.want || !errors.Is(err, c.fail) {
			t.Error(c, r, err)
		}
		d.Close()
	}
}

func TestPrintWithoutPortal(t *testing.T) {
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(startBus(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Print(ctx5(t), shell.PrintDialog{}, shell.PrintDocument{PDF: []byte("%PDF")}); !errors.Is(err, shell.ErrUnavailable) {
		t.Error(err)
	}
}
