//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#include <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

static char *readPasteboard(void) {
 @autoreleasepool {
 NSString *value = [[NSPasteboard generalPasteboard] stringForType:NSPasteboardTypeString];
 return strdup(value ? [value UTF8String] : "");
 }
}
static int writePasteboard(const char *text, int length) {
 @autoreleasepool {
 NSString *value = [[[NSString alloc] initWithBytes:text length:length encoding:NSUTF8StringEncoding] autorelease];
 if (!value) return 0;
 NSPasteboard *board = [NSPasteboard generalPasteboard];
 [board clearContents];
 return [board setString:value forType:NSPasteboardTypeString];
 }
}
*/
import "C"

import (
	"errors"
	"unsafe"

	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

type DesktopClipboard struct{}

func init() { clipboardBindings = []interface{}{&DesktopClipboard{}} }
func (*DesktopClipboard) ReadText() string {
	commandtrace.Command("pbpaste")
	p := C.readPasteboard()
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

func (*DesktopClipboard) WriteText(value string) (bool, error) {
	commandtrace.Command("pbcopy")
	p := C.CString(value)
	defer C.free(unsafe.Pointer(p))
	if C.writePasteboard(p, C.int(len(value))) == 0 {
		return false, errors.New("macOS clipboard write failed")
	}
	return true, nil
}
