//go:build linux && desktop && gtk3

package main

/*
#cgo pkg-config: gtk+-3.0
#include <stdlib.h>
#include <gtk/gtk.h>

// GTK paints the menus in the desktop's colours. The window is one thing only
// when they match the page below, so they take the page's.
static void paint(const char *css) {
	static GtkCssProvider *provider = NULL;
	GdkScreen *screen = gdk_screen_get_default();
	if (screen == NULL) return;
	if (provider == NULL) {
		provider = gtk_css_provider_new();
		// Above the user's own gtk.css, where a desktop may keep its theme.
		gtk_style_context_add_provider_for_screen(screen, GTK_STYLE_PROVIDER(provider),
			GTK_STYLE_PROVIDER_PRIORITY_USER + 1);
	}
	gtk_css_provider_load_from_data(provider, css, -1, NULL);
}
*/
import "C"

import (
	"fmt"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func paintMenus(dark bool) {
	// The page's --paper, --side, --pick, --ink and --dim.
	paper, side, pick, ink, dim := "#f4f1eb", "#eae6de", "#d9d3c7", "#211d1a", "#5b544d"
	if dark {
		paper, side, pick, ink, dim = "#1c1a19", "#242120", "#3a3532", "#e9e0cf", "#ada392"
	}
	css := C.CString(fmt.Sprintf(`
menubar { background: %[1]s; color: %[4]s; box-shadow: none; border: none; }
menu, .context-menu { background: %[2]s; color: %[4]s; }
menubar > menuitem, menu menuitem { color: %[4]s; }
menubar > menuitem:hover, menu menuitem:hover { background: %[3]s; color: %[4]s; }
menu menuitem accelerator { color: %[5]s; }
menu menuitem:disabled, menu menuitem:disabled label { color: alpha(%[4]s, 0.45); }`, paper, side, pick, ink, dim))
	defer C.free(unsafe.Pointer(css))
	application.InvokeSync(func() { C.paint(css) })
}
